package commands

import "encoding/json"

// nestedschema.go is the on-disk shape of config/locale/commands.yaml
// (2026-08-29: moved here from settings/commands.json, "قوانین داخل
// config" — same nested shape, same flattening, just a different home
// and format): commands grouped by the object they act on, then by the
// action they perform on it (2026-08-26 restructuring — the old file was
// one flat {commandID: {en, fa}} object, hard to scan across ~150 entries
// with no grouping at all).
//
//	{
//	  "titleuser": {
//	    "set":   {"id": "settitle",   "en": ["settitle"],   "fa": ["لقب", "تنظیم لقب"]},
//	    "clear": {"id": "cleartitle", "en": ["cleartitle"], "fa": ["حذف لقب"]}
//	  },
//	  "ban": {
//	    "set":   {"id": "ban",     "en": ["ban"],     "fa": ["بن", "مسدود"]},
//	    "clear": {"id": "unban",   "en": ["unban"],   "fa": ["رفع بن"]},
//	    "list":  {"id": "banlist", "en": ["banlist"], "fa": ["لیست بن"]}
//	  }
//	}
//
// Action keys started as a small closed vocabulary (set/clear/add/remove/
// get/list/do) but grew organically as more groups were added — a bespoke
// verb (resync/checkin/setpolicy/...) is fine wherever none of the common
// ones fit; nothing here or in config/schemas/locale-commands.schema.json
// enumerates a fixed set. A command with no natural sibling still gets its
// own single-entry group named after itself, not a catch-all bucket —
// grouping by concept, even a concept with one member, is what makes the
// file scannable.
//
// This is purely a disk-format concern: flattenNestedTriggers converts it
// into the flat map[commandID]map[lang][]word shape every downstream
// consumer (rebuildIndex, mergeTriggers, PublishTriggers, the NATS KV wire
// format, the embedded baseline) has always used and continues to use
// unchanged — Resolve(), the registry, and everything in commands.go are
// completely unaware this nested shape exists.
type nestedCommandEntry struct {
	ID string   `json:"id"`
	En []string `json:"en,omitempty"`
	Fa []string `json:"fa,omitempty"`
}

// flattenNestedTriggers converts the nested on-disk schema into the flat
// runtime shape. A malformed entry (empty "id") is skipped rather than
// panicking — the caller already treats a whole-file parse failure as
// "keep the previous catalog" (see BuildTriggersFromDir), and one bad
// entry inside an otherwise-valid file shouldn't take every other command
// down with it.
func flattenNestedTriggers(nested map[string]map[string]nestedCommandEntry) map[string]map[string][]string {
	flat := make(map[string]map[string][]string, len(nested)*2)
	for _, actions := range nested {
		for _, entry := range actions {
			if entry.ID == "" {
				continue
			}
			langs := make(map[string][]string, 2)
			if len(entry.En) > 0 {
				langs["en"] = entry.En
			}
			if len(entry.Fa) > 0 {
				langs["fa"] = entry.Fa
			}
			flat[entry.ID] = langs
		}
	}
	return flat
}

// unmarshalNestedTriggers is the shared parse-then-flatten step both
// loadTriggersJSON (the embedded baseline) and BuildTriggersFromDir (the
// live override file) call — one place decodes the nested shape, so the
// two can never drift into accepting different schemas.
func unmarshalNestedTriggers(raw []byte) (map[string]map[string][]string, error) {
	var nested map[string]map[string]nestedCommandEntry
	if err := json.Unmarshal(raw, &nested); err != nil {
		return nil, err
	}
	return flattenNestedTriggers(nested), nil
}
