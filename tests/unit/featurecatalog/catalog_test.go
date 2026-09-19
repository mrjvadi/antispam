package featurecatalog_test

import (
	"testing"

	"github.com/mrjvadi/antispamV2/services/command-handler/cmdhandler"
	"github.com/mrjvadi/antispamV2/shared/commands"
	"github.com/mrjvadi/antispamV2/shared/features"
)

// catalog_test.go cross-checks shared/features' catalog against the real
// command registry and the real /panel toggle list.
//
// This lives in tests/unit rather than beside either package because it
// is the only place that can see all three at once. It exists because
// the first version of the catalog silently contained three typo'd
// command ids ("setcaptchakick", "setcaptchaattempts", "setautolock") —
// and a typo here is invisible at runtime in the worst possible way: the
// misspelled id gates nothing, so the REAL command stays permanently
// available no matter how many times an operator switches the feature
// off, with no error anywhere.

func TestEveryCatalogCommandExists(t *testing.T) {
	for _, f := range features.Catalog {
		for _, c := range f.Commands {
			if _, ok := commands.Get(commands.ID(c)); !ok {
				t.Errorf("feature %q claims command %q, which is not in the command registry — "+
					"that command would silently stay enabled when the feature is switched off", f.ID, c)
			}
		}
	}
}

func TestEveryCatalogToggleExists(t *testing.T) {
	for _, f := range features.Catalog {
		for _, key := range f.Toggles {
			if _, ok := cmdhandler.ToggleExists(key); !ok {
				t.Errorf("feature %q claims /panel toggle %q, which does not exist — "+
					"switching the feature off would hide nothing", f.ID, key)
			}
		}
	}
}
