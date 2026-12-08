package model

// ReceiptSource identifies the Telegram request, including the topic for replies.
type ReceiptSource struct {
	OwnerID, ChatID                     int64
	MessageID, ThreadID, PhotoMessageID int
	FileID                              string
}

type ReceiptItem struct {
	Name       string
	PriceMinor int64
	ID         string
	ClaimedBy  int64
}

type Receipt struct {
	ID, Status string
	Revision   int32
	ReceiptSource
	Items []ReceiptItem
}
