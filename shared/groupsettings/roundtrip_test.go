package groupsettings

import (
	"math/rand"
	"reflect"
	"testing"
	"time"
)

// roundtrip_test.go proves every Settings field survives a trip through the
// Mongo document and back.
//
// Written 2026-08-22 after a live report that the profanity lock "can
// neither be turned off nor configured". The cause was one missing line:
// BlockProfanity was mapped doc->Settings but not Settings->doc. Reads
// looked correct, so nothing failed visibly — the value was simply dropped
// on every write and reverted to its default. The panel button appeared
// inert, and because a lock's action row only opens when the lock is
// switched ON, the lock could never be given an action either.
//
// The two mapping functions are long, hand-written, and parallel. Adding a
// field means remembering both halves, and forgetting one is invisible.
// This test walks the struct by reflection instead of trusting that memory:
// fill every field with a distinctive non-zero value, convert both ways,
// and require the result to be identical.

// fillDistinct sets every field of v to a non-zero, field-specific value so
// a dropped field shows up as a difference rather than coinciding with the
// zero value it was never written from.
func fillDistinct(t *testing.T, v reflect.Value, seed *int64) {
	t.Helper()
	for i := 0; i < v.NumField(); i++ {
		f := v.Field(i)
		if !f.CanSet() {
			continue
		}
		*seed++
		n := *seed
		switch f.Kind() {
		case reflect.Bool:
			f.SetBool(true)
		case reflect.String:
			f.SetString("v" + time.Duration(n).String())
		case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
			f.SetInt(n + 1)
		case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
			f.SetUint(uint64(n + 1))
		case reflect.Float32, reflect.Float64:
			f.SetFloat(float64(n) + 0.5)
		case reflect.Ptr:
			p := reflect.New(f.Type().Elem())
			switch p.Elem().Kind() {
			case reflect.Struct:
				fillDistinct(t, p.Elem(), seed)
			case reflect.Bool:
				// false is the interesting value here: it is what a dropped
				// *bool silently reverts away from, which is exactly the
				// profanity bug this test exists for.
				p.Elem().SetBool(false)
			case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
				p.Elem().SetInt(n + 7)
			case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
				p.Elem().SetUint(uint64(n + 7))
			case reflect.Float32, reflect.Float64:
				p.Elem().SetFloat(float64(n) + 1.5)
			case reflect.String:
				p.Elem().SetString("p")
			default:
				continue // pointer to a map/slice/etc: not a scalar setting
			}
			f.Set(p)
		case reflect.Struct:
			fillDistinct(t, f, seed)
		default:
			// Maps, slices, funcs: left at their zero value. They round-trip
			// through their own dedicated converters, which have their own
			// tests; an empty one still proves the field is not dropped
			// outright only if it is non-nil, so they are covered separately.
		}
	}
}

// derivedOnWrite lists fields the writer deliberately recomputes rather
// than carrying across, so a difference is correct behaviour rather than a
// dropped value. Keep this list short and justified: every entry is a hole
// in the guard.
var derivedOnWrite = map[string]bool{
	// Stamped by messageLifetimeDocSchemaVersion, which writes 0 for a
	// group that has never configured message lifetimes so their documents
	// stay byte-identical to pre-feature ones.
	"MessageLifetimeSchemaVersion": true,
}

// TestSettingsDocRoundTripPreservesEveryScalarField is the guard.
func TestSettingsDocRoundTripPreservesEveryScalarField(t *testing.T) {
	var original Settings
	seed := rand.Int63n(1000)
	fillDistinct(t, reflect.ValueOf(&original).Elem(), &seed)

	got := settingsFromDoc(docFromSettings(-100123, original, 7))

	ov := reflect.ValueOf(original)
	gv := reflect.ValueOf(got)
	typ := ov.Type()

	var dropped []string
	for i := 0; i < typ.NumField(); i++ {
		name := typ.Field(i).Name
		of, gf := ov.Field(i), gv.Field(i)

		if derivedOnWrite[name] {
			continue
		}
		switch of.Kind() {
		case reflect.Map, reflect.Slice, reflect.Func, reflect.Chan, reflect.Interface:
			continue // covered by their own converters' tests
		case reflect.Struct:
			// Composite settings (message templates, chat status, ...) have
			// their own dedicated round-trip tests in this package, which
			// compare them properly. Comparing them here would only report
			// nil-vs-empty-slice differences from this test's own filler.
			continue
		}
		if of.Kind() == reflect.Ptr {
			if of.IsNil() {
				continue
			}
			if gf.IsNil() {
				dropped = append(dropped, name+" (pointer lost — written as nil)")
				continue
			}
			if !reflect.DeepEqual(of.Elem().Interface(), gf.Elem().Interface()) {
				dropped = append(dropped, name)
			}
			continue
		}
		if !reflect.DeepEqual(of.Interface(), gf.Interface()) {
			dropped = append(dropped, name)
		}
	}

	if len(dropped) > 0 {
		t.Errorf("%d Settings field(s) did not survive the Mongo round trip: %v\n\n"+
			"A field mapped in only one direction reads back correctly but is "+
			"silently discarded on every write, so the setting appears to save "+
			"and then revert. Add the missing line to settingsFromDoc or "+
			"docFromSettings in shared/groupsettings/store.go.", len(dropped), dropped)
	}
}

// TestProfanityFalseSurvivesRoundTrip is the specific live bug, stated in
// the terms a person reported it: turning the profanity lock off must stay
// off.
func TestProfanityFalseSurvivesRoundTrip(t *testing.T) {
	off := false
	s := Settings{BlockProfanity: &off}

	got := settingsFromDoc(docFromSettings(-100123, s, 1))

	if got.BlockProfanity == nil {
		t.Fatal("BlockProfanity came back nil after being set to false — nil means " +
			"enabled, so the lock switches itself back on every time it is saved")
	}
	if *got.BlockProfanity {
		t.Error("BlockProfanity came back true after being set to false")
	}
	if got.ProfanityEnabled() {
		t.Error("ProfanityEnabled() is true after the lock was turned off")
	}
}
