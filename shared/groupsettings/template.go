package groupsettings

import (
	"html"
	"strconv"
	"strings"
)

// TemplateVars are the placeholders MessageTemplate.Text may reference —
// plan 008 §8.5's list, restricted to the values this project can already
// cheaply provide at send time (member_count needs a live Telegram call
// and is filled in by the caller only when it already made one for another
// reason — see command-handler/eventsmanager call sites).
type TemplateVars struct {
	FirstName     string
	LastName      string
	Username      string
	UserID        int64
	GroupTitle    string
	GroupUsername string
	MemberCount   *int
}

// RenderTemplate substitutes {placeholder} tokens in tpl.Text with vars,
// HTML-escaping every user-controlled value first (plan 008 §8.5: "HTML
// user-controlled باید escape شود... نباید به injection markup منجر شود").
// GroupTitle/GroupUsername come from Telegram metadata too and are
// escaped the same way — a group admin can set a title containing HTML-
// significant characters just as easily as a member can set their name.
func RenderTemplate(tpl MessageTemplate, vars TemplateVars) string {
	mention := html.EscapeString(strings.TrimSpace(vars.FirstName + " " + vars.LastName))
	if mention == "" {
		mention = strconv.FormatInt(vars.UserID, 10)
	}
	replacer := strings.NewReplacer(
		"{first_name}", html.EscapeString(vars.FirstName),
		"{last_name}", html.EscapeString(vars.LastName),
		"{username}", html.EscapeString(vars.Username),
		"{user_id}", strconv.FormatInt(vars.UserID, 10),
		"{mention}", `<a href="tg://user?id=`+strconv.FormatInt(vars.UserID, 10)+`">`+mention+`</a>`,
		"{group_title}", html.EscapeString(vars.GroupTitle),
		"{group_username}", html.EscapeString(vars.GroupUsername),
	)
	text := replacer.Replace(tpl.Text)
	if vars.MemberCount != nil {
		text = strings.ReplaceAll(text, "{member_count}", strconv.Itoa(*vars.MemberCount))
	}
	return text
}
