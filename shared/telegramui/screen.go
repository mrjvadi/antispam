package telegramui

// KeyboardSpec is an inline keyboard as rows of typed buttons. The §6.2
// "in a 2-column row, every active locale's label must be short, else use
// 1 column" rule is a rendering/layout concern (item 3, deferred — see
// plan 027's Scope boundaries), not encoded in this type.
type KeyboardSpec struct {
	Rows [][]ButtonSpec
}

// ScreenSpec is the top-level "one screen/message" unit later phases
// (panel, help, setup, review queue, recommendations) build their content
// from.
type ScreenSpec struct {
	TitleKey  string
	BodyNodes []InlineNode
	Keyboard  *KeyboardSpec
}
