package actionworker

import (
	"testing"

	"github.com/mrjvadi/antispamV2/shared/models"
)

func TestNightModeTaskMatchesCurrentSchedule(t *testing.T) {
	current := models.NightModeCheckTask{StartHour: 23, EndHour: 7, Timezone: "Asia/Tehran"}
	if !nightModeTaskMatchesSettings(current, 23, 7, "Asia/Tehran") {
		t.Fatal("current task was treated as stale")
	}
	for _, stale := range []models.NightModeCheckTask{
		{StartHour: 22, EndHour: 7, Timezone: "Asia/Tehran"},
		{StartHour: 23, EndHour: 8, Timezone: "Asia/Tehran"},
		{StartHour: 23, EndHour: 7, Timezone: "UTC"},
		{}, // tasks created before schedule revision fields existed
	} {
		if nightModeTaskMatchesSettings(stale, 23, 7, "Asia/Tehran") {
			t.Fatalf("stale task matched: %+v", stale)
		}
	}
}
