package server

import (
	"context"
	"errors"
	"fmt"
	"html"
	"strings"

	tele "gopkg.in/telebot.v4"
	"marilyn_manson_bot/internal/model"
)

func creditorEntries(ctx context.Context, balances []model.CreditorBalance, getChat func(int64) (*tele.Chat, error)) []model.DebtListEntry {
	entries := make([]model.DebtListEntry, len(balances))
	for i, b := range balances {
		entries[i] = model.DebtListEntry{Nickname: fmt.Sprintf("ID %d", b.CollectorID), Amount: b.Amount, Participants: []int64{b.CollectorID}}
	}
	type profile struct {
		chat *tele.Chat
		err  error
	}
	// Telebot's getChat has no context parameter. At most one lookup is in
	// flight, and it can finish after the list has been sent with ID links.
	result := make(chan profile, 1)
	for i, b := range balances {
		if ctx.Err() != nil {
			break
		}
		go func(id int64) {
			chat, err := getChat(id)
			result <- profile{chat, err}
		}(b.CollectorID)
		select {
		case <-ctx.Done():
			return entries
		case p := <-result:
			var flood tele.FloodError
			if errors.As(p.err, &flood) {
				return entries
			}
			if p.err == nil && p.chat != nil {
				if p.chat.Username != "" {
					entries[i].Nickname = "@" + p.chat.Username
				} else if name := strings.Join(strings.Fields(p.chat.FirstName+" "+p.chat.LastName), " "); name != "" {
					entries[i].Nickname = name
				}
			}
		}
	}
	return entries
}

func sendDebtList(c tele.Context, heading string, entries []model.DebtListEntry) error {
	for _, part := range debtListParts(heading, entries) {
		if err := replyInMessageThread(c, part, tele.ModeHTML); err != nil {
			return err
		}
	}
	return nil
}

func debtListParts(heading string, entries []model.DebtListEntry) []string {
	if len(entries) == 0 {
		return []string{"Долгов нет"}
	}
	var parts []string
	var b strings.Builder
	mentions := 0
	b.WriteString(heading)
	b.WriteByte('\n')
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
