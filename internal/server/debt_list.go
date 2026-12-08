package server

import (
	"fmt"
	"html"
	"strings"

	"marilyn_manson_bot/internal/model"
)

func debtListParts(entries []model.DebtListEntry) []string {
	if len(entries) == 0 {
		return []string{"Долгов нет"}
	}
	var parts []string
	var b strings.Builder
	mentions := 0
	b.WriteString("Должны тебе:\n")
	appendText := func(text string, mention bool) {
		// Keep each mention and its markup together when splitting the list.
		if b.Len()+len(text) > 4096 || (mention && mentions == 100) {
			parts = append(parts, b.String())
			b.Reset()
			mentions = 0
		}
		b.WriteString(text)
		if mention {
			mentions++
		}
	}
	for _, e := range entries {
		label := html.EscapeString(e.Nickname)
		amount := fmt.Sprintf(" %d RUB\n", e.Amount)
		if len(e.Participants) == 0 {
			appendText(label+amount, false)
			continue
		}
		for i, id := range e.Participants {
			text := fmt.Sprintf("<a href=\"tg://user?id=%d\">%s</a>", id, label)
			if i == len(e.Participants)-1 {
				text += amount
			} else {
				text += " "
			}
			appendText(text, true)
		}
	}
	return append(parts, b.String())
}
