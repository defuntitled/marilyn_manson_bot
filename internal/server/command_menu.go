package server

import (
	"strings"

	tele "gopkg.in/telebot.v4"
)

type menuAction struct {
	label, command, prompt string
}

var privateMenu = [][]menuAction{
	{{"Список долгов", "/list", ""}, {"Кому я должен", "/owe", ""}},
	{{"Добавить долг", "/add", "Чтобы добавить долг, отправьте никнейм и сумму в рублях, например @alex 100."},
		{"Узнать долг", "/debt", "Чтобы узнать сумму долга, отправьте никнейм, например @alex."}},
	{{"Погасить долг", "/close", "Чтобы погасить долг, отправьте никнейм, например @alex."},
		{"Удалить долг", "/delete", "Чтобы выбрать долг для удаления, отправьте никнейм, например @alex."}},
	{{"Мои чеки", "/receipt", ""}, {"Открыть чек", "/receipt", "Чтобы открыть чек, отправьте его ID из списка «Мои чеки»."}},
	{{"Исправить позицию", "/item", "Чтобы исправить позицию, отправьте через пробел ID чека, номер позиции, новую цену в рублях и название."},
		{"Отменить чек", "/cancel", "Чтобы отменить чек, отправьте его ID из списка «Мои чеки»."}},
	{{"Справка", "/help", ""}},
}

func (ui receiptUI) showCommandMenu(c tele.Context) error {
	m := c.Message()
	if m == nil || m.Chat == nil {
		return nil
	}
	if isPrivateUser(m) {
		return c.Reply(helpText, privateCommandKeyboard())
	}
	if m.Chat.Type == tele.ChatGroup || m.Chat.Type == tele.ChatSuperGroup {
		menu := &tele.ReplyMarkup{ResizeKeyboard: true, IsPersistent: true, Selective: true}
		menu.Reply(menu.Row(menu.Text("/list@"+ui.username), menu.Text("/help@"+ui.username)))
		groupHelp := "Нажмите /list, чтобы увидеть, кто должен вам по чекам этой группы. Если включено распознавание, отправьте фото чека. Если бот его не увидел, ответьте на фото с @" + ui.username + "."
		return replyInMessageThread(c, groupHelp, menu)
	}
	return nil
}

func privateCommandKeyboard() *tele.ReplyMarkup {
	menu := &tele.ReplyMarkup{ResizeKeyboard: true, IsPersistent: true}
	for _, actions := range privateMenu {
		var row []tele.ReplyButton
		for _, action := range actions {
			row = append(row, tele.ReplyButton{Text: action.label})
		}
		menu.ReplyKeyboard = append(menu.ReplyKeyboard, row)
	}
	return menu
}

func (a menuAction) selectAction(bot *tele.Bot, c tele.Context) error {
	if !isPrivateUser(c.Message()) {
		return nil
	}
	if a.prompt != "" {
		return c.Reply(a.prompt, &tele.ReplyMarkup{ForceReply: true})
	}
	return a.run(bot, c, "")
}

func menuReply(bot *tele.Bot, c tele.Context) error {
	m := c.Message()
	if !isPrivateUser(m) || m.ReplyTo == nil {
		return nil
	}
	prompt := m.ReplyTo
	if prompt.Chat == nil || prompt.Chat.ID != m.Chat.ID || prompt.Sender == nil || prompt.Sender.ID != bot.Me.ID || prompt.Origin != nil || prompt.IsForwarded() {
		return nil
	}
	for _, row := range privateMenu {
		for _, action := range row {
			if action.prompt != "" && prompt.Text == action.prompt {
				return action.run(bot, c, m.Text)
			}
		}
	}
	return nil
}

func (a menuAction) run(bot *tele.Bot, c tele.Context, args string) error {
	// Dispatch through the same command handler without changing the incoming update.
	update := c.Update()
	msg := *update.Message
	msg.Payload = strings.TrimSpace(args)
	msg.Text = a.command
	if msg.Payload != "" {
		msg.Text += " " + msg.Payload
	}
	update.Message = &msg
	ctx := bot.NewContext(update)
	if a.prompt == "" {
		return bot.Trigger(a.command, ctx)
	}
	// ForceReply takes the place of the persistent keyboard in Telegram clients.
	result := &menuResult{Context: ctx}
	if err := bot.Trigger(a.command, result); err != nil || result.restored {
		return err
	}
	// A receipt or deletion confirmation needs its own inline keyboard.
	return ctx.Send("Клавиатура команд", privateCommandKeyboard())
}

type menuResult struct {
	tele.Context
	restored bool
}

func (c *menuResult) Reply(what any, opts ...any) error {
	if !c.restored && len(opts) == 0 {
		opts = append(opts, privateCommandKeyboard())
		c.restored = true
	}
	return c.Context.Reply(what, opts...)
}
