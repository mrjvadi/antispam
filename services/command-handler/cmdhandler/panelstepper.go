package cmdhandler

// panelstepper.go is a small, reusable "◀ value ▶" building block for any
// panel screen that steps a setting through a fixed ladder of sane values —
// this project's inline-keyboard panel has no free-form numeric input flow
// at all (see panellifetime.go's own doc comment), so "adjustable" always
// means "steps through a fixed list," never typed entry.
//
// panellockmode.go already has its own copy of this exact idea
// (lockModeDurationSteps/nearestDurationStepIndex/stepDuration), scoped
// specifically to mute-duration seconds and rendered with humanDuration.
// This is the general form — any []int ladder, any display formatting —
// for the 2026-09-03 Advanced Settings edit screens (warn limit, flood
// message-count/window, text-length limit) that step a plain count rather
// than a duration. Kept as its own file/functions rather than merged into
// panellockmode.go's version so the two can be edited independently.

// nearestLadderIndex finds the entry in ladder closest to value, so a value
// that fell outside the fixed ladder (e.g. one set by the typed command
// grammar, which accepts any positive integer) still gives ◀/▶ a sensible
// starting point instead of snapping to one end.
func nearestLadderIndex(ladder []int, value int) int {
	best := 0
	bestDiff := -1
	for i, v := range ladder {
		diff := v - value
		if diff < 0 {
			diff = -diff
		}
		if bestDiff == -1 || diff < bestDiff {
			bestDiff = diff
			best = i
		}
	}
	return best
}

// stepLadder moves current one entry up ("inc") or down ("dec") ladder,
// clamped at either end — pressing ▶ on the last step or ◀ on the first is
// a harmless no-op re-render, the same "clamp, don't error" convention
// stepDuration (panellockmode.go) already uses.
func stepLadder(ladder []int, current int, dir string) int {
	if len(ladder) == 0 {
		return current
	}
	idx := nearestLadderIndex(ladder, current)
	switch dir {
	case "inc":
		if idx < len(ladder)-1 {
			idx++
		}
	case "dec":
		if idx > 0 {
			idx--
		}
	}
	return ladder[idx]
}

// stepperRow builds one "◀ <label> ▶" row. middleRoute is a no-op re-render
// route, the same convention lockModeDurationRow (panellockmode.go) uses
// for its own middle button: tapping it just redraws the screen exactly as
// it already is.
func stepperRow(label, decRoute, middleRoute, incRoute string) []inlineButton {
	return []inlineButton{
		{Text: "◀", CallbackData: decRoute},
		{Text: label, CallbackData: middleRoute},
		{Text: "▶", CallbackData: incRoute},
	}
}
