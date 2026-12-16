package recap

import (
	"encoding/json"
	"strings"
)

const (
	cmdPing = 0
	cmdPong = 10000
	cmdChat = 93101
)

type ChatSender struct {
	SenderChannelID string
	MessageTimeMs   int64
}

func ServerNumber(chatChannelID string) int {
	var sum int
	for _, r := range chatChannelID {
		sum += int(r)
	}
	if sum < 0 {
		sum = -sum
	}
	return (sum % 9) + 1
}

func ParseChatFrame(raw []byte) (cmd int, senders []ChatSender, err error) {
	if len(raw) == 0 {
		return -1, nil, nil
	}
	var root struct {
		Cmd int             `json:"cmd"`
		Bdy json.RawMessage `json:"bdy"`
	}
	if err := json.Unmarshal(raw, &root); err != nil {
		return -1, nil, err
	}
	if root.Cmd != cmdChat || len(root.Bdy) == 0 {
		return root.Cmd, nil, nil
	}

	trimmed := strings.TrimSpace(string(root.Bdy))
	if strings.HasPrefix(trimmed, "[") {
		var items []json.RawMessage
		if err := json.Unmarshal(root.Bdy, &items); err != nil {
			return root.Cmd, nil, err
		}
		for _, item := range items {
			if s, ok := readSender(item); ok {
				senders = append(senders, s)
			}
		}
	} else if strings.HasPrefix(trimmed, "{") {
		if s, ok := readSender(root.Bdy); ok {
			senders = append(senders, s)
		}
	}
	return root.Cmd, senders, nil
}

func readSender(raw json.RawMessage) (ChatSender, bool) {
	var item struct {
		UID     string          `json:"uid"`
		Profile json.RawMessage `json:"profile"`
		MsgTime *int64          `json:"msgTime"`
	}
	if err := json.Unmarshal(raw, &item); err != nil {
		return ChatSender{}, false
	}
	id := strings.TrimSpace(item.UID)
	if id == "" || strings.EqualFold(id, "anonymous") {
		id = readProfileUserID(item.Profile)
	}
	if id == "" || strings.EqualFold(id, "anonymous") {
		return ChatSender{}, false
	}
	if item.MsgTime == nil {
		return ChatSender{}, false
	}
	return ChatSender{SenderChannelID: id, MessageTimeMs: *item.MsgTime}, true
}

func readProfileUserID(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	trimmed := strings.TrimSpace(string(raw))
	if strings.HasPrefix(trimmed, "\"") {
		var str string
		if err := json.Unmarshal(raw, &str); err != nil || strings.TrimSpace(str) == "" {
			return ""
		}
		var nested struct {
			UserIDHash string `json:"userIdHash"`
		}
		if err := json.Unmarshal([]byte(str), &nested); err != nil {
			return ""
		}
		return strings.TrimSpace(nested.UserIDHash)
	}
	if strings.HasPrefix(trimmed, "{") {
		var nested struct {
			UserIDHash string `json:"userIdHash"`
		}
		if err := json.Unmarshal(raw, &nested); err != nil {
			return ""
		}
		return strings.TrimSpace(nested.UserIDHash)
	}
	return ""
}
