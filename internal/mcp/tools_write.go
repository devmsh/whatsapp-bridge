package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"

	"github.com/mark3labs/mcp-go/mcp"
)

// ── Tool definitions ────────────────────────────────────────────────

func toolSend() mcp.Tool {
	return mcp.NewTool("wa_send",
		mcp.WithDescription("Send a WhatsApp message (text and/or media). Requires the bridge daemon to be running."),
		mcp.WithString("jid", mcp.Required(), mcp.Description("Recipient JID (e.g. 966500000101@s.whatsapp.net or 120363000000000002@g.us)")),
		mcp.WithString("message", mcp.Description("Text message to send")),
		mcp.WithString("media_path", mcp.Description("Absolute path to media file to send")),
		mcp.WithBoolean("ptt", mcp.Description("Send audio as voice note (push-to-talk). Only applies to audio files.")),
		mcp.WithToolAnnotation(mcp.ToolAnnotation{
			ReadOnlyHint:    mcp.ToBoolPtr(false),
			DestructiveHint: mcp.ToBoolPtr(false),
		}),
	)
}

func toolReply() mcp.Tool {
	return mcp.NewTool("wa_reply",
		mcp.WithDescription("Reply to a specific WhatsApp message (quoted reply). Requires the bridge daemon to be running."),
		mcp.WithString("chat_jid", mcp.Required(), mcp.Description("Chat JID where the original message is")),
		mcp.WithString("message_id", mcp.Required(), mcp.Description("ID of the message to reply to")),
		mcp.WithString("message", mcp.Required(), mcp.Description("Reply text")),
		mcp.WithString("media_path", mcp.Description("Optional media file to include in reply")),
		mcp.WithToolAnnotation(mcp.ToolAnnotation{
			ReadOnlyHint:    mcp.ToBoolPtr(false),
			DestructiveHint: mcp.ToBoolPtr(false),
		}),
	)
}

func toolReact() mcp.Tool {
	return mcp.NewTool("wa_react",
		mcp.WithDescription("React to a WhatsApp message with an emoji. Requires the bridge daemon to be running."),
		mcp.WithString("chat_jid", mcp.Required(), mcp.Description("Chat JID where the message is")),
		mcp.WithString("message_id", mcp.Required(), mcp.Description("ID of the message to react to")),
		mcp.WithString("emoji", mcp.Required(), mcp.Description("Emoji to react with (e.g. 👍, ❤️, 😂)")),
		mcp.WithToolAnnotation(mcp.ToolAnnotation{
			ReadOnlyHint:    mcp.ToBoolPtr(false),
			DestructiveHint: mcp.ToBoolPtr(false),
		}),
	)
}

func toolTTSSend() mcp.Tool {
	return mcp.NewTool("wa_voice",
		mcp.WithDescription("Generate speech from text using ElevenLabs TTS and send it as a WhatsApp voice note. Requires ELEVENLABS_API_KEY and ELEVENLABS_VOICE_ID env vars (or pass voice_id)."),
		mcp.WithString("jid", mcp.Required(), mcp.Description("Recipient JID (e.g. 966500000101@s.whatsapp.net or 120363000000000002@g.us)")),
		mcp.WithString("text", mcp.Required(), mcp.Description("Text to convert to speech and send as voice note")),
		mcp.WithString("voice_id", mcp.Description("ElevenLabs voice ID (defaults to ELEVENLABS_VOICE_ID env var)")),
		mcp.WithString("model_id", mcp.Description("ElevenLabs model ID (defaults to eleven_multilingual_v2)")),
		mcp.WithToolAnnotation(mcp.ToolAnnotation{
			ReadOnlyHint:    mcp.ToBoolPtr(false),
			DestructiveHint: mcp.ToBoolPtr(false),
		}),
	)
}

func toolMention() mcp.Tool {
	return mcp.NewTool("wa_mention",
		mcp.WithDescription("Send a WhatsApp message that mentions specific people. Automatically resolves phone numbers to JIDs/LIDs from the contacts database. Use this instead of wa_send whenever you need to @mention someone in a group."),
		mcp.WithString("jid", mcp.Required(), mcp.Description("Chat JID to send to (e.g. group JID)")),
		mcp.WithString("message", mcp.Required(), mcp.Description("Message text, include @phone_number for each mention (e.g. '@96170000101 check this out')")),
		mcp.WithString("mentioned_phones", mcp.Required(), mcp.Description("Comma-separated phone numbers to mention (e.g. '96170000101,966500000101'). The tool resolves JIDs/LIDs automatically.")),
		mcp.WithToolAnnotation(mcp.ToolAnnotation{
			ReadOnlyHint:    mcp.ToBoolPtr(false),
			DestructiveHint: mcp.ToBoolPtr(false),
		}),
	)
}

func toolDelete() mcp.Tool {
	return mcp.NewTool("wa_delete",
		mcp.WithDescription("Delete (revoke) a WhatsApp message for everyone. Requires the bridge daemon to be running."),
		mcp.WithString("chat_jid", mcp.Required(), mcp.Description("Chat JID where the message is")),
		mcp.WithString("message_id", mcp.Required(), mcp.Description("ID of the message to delete")),
		mcp.WithToolAnnotation(mcp.ToolAnnotation{
			ReadOnlyHint:    mcp.ToBoolPtr(false),
			DestructiveHint: mcp.ToBoolPtr(true),
		}),
	)
}

func toolEdit() mcp.Tool {
	return mcp.NewTool("wa_edit",
		mcp.WithDescription("Edit a sent WhatsApp message. Requires the bridge daemon to be running."),
		mcp.WithString("chat_jid", mcp.Required(), mcp.Description("Chat JID where the message is")),
		mcp.WithString("message_id", mcp.Required(), mcp.Description("ID of the message to edit")),
		mcp.WithString("new_text", mcp.Required(), mcp.Description("New text content to replace the message with")),
		mcp.WithToolAnnotation(mcp.ToolAnnotation{
			ReadOnlyHint:    mcp.ToBoolPtr(false),
			DestructiveHint: mcp.ToBoolPtr(false),
		}),
	)
}

func toolMarkRead() mcp.Tool {
	return mcp.NewTool("wa_mark_read",
		mcp.WithDescription("Mark WhatsApp messages as read. Requires the bridge daemon to be running."),
		mcp.WithString("chat_jid", mcp.Required(), mcp.Description("Chat JID")),
		mcp.WithString("message_ids", mcp.Required(), mcp.Description("Comma-separated message IDs to mark as read")),
		mcp.WithToolAnnotation(mcp.ToolAnnotation{
			ReadOnlyHint:    mcp.ToBoolPtr(false),
			DestructiveHint: mcp.ToBoolPtr(false),
		}),
	)
}

// ── Handlers ────────────────────────────────────────────────────────

func (s *Server) handleSend(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	args := req.GetArguments()

	jid, _ := args["jid"].(string)
	if jid == "" {
		return mcp.NewToolResultError("jid is required"), nil
	}

	message, _ := args["message"].(string)
	mediaPath, _ := args["media_path"].(string)
	if message == "" && mediaPath == "" {
		return mcp.NewToolResultError("message or media_path is required"), nil
	}

	payload := map[string]interface{}{
		"jid":     jid,
		"message": message,
	}
	if mediaPath != "" {
		payload["media_path"] = mediaPath
	}
	if ptt, ok := args["ptt"].(bool); ok && ptt {
		payload["ptt"] = true
	}

	return s.postAPIAny("/send", payload)
}

func (s *Server) handleTTSSend(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	args := req.GetArguments()

	jid, _ := args["jid"].(string)
	if jid == "" {
		return mcp.NewToolResultError("jid is required"), nil
	}
	text, _ := args["text"].(string)
	if text == "" {
		return mcp.NewToolResultError("text is required"), nil
	}

	payload := map[string]interface{}{
		"jid":  jid,
		"text": text,
	}
	if voiceID, _ := args["voice_id"].(string); voiceID != "" {
		payload["voice_id"] = voiceID
	}
	if modelID, _ := args["model_id"].(string); modelID != "" {
		payload["model_id"] = modelID
	}

	return s.postAPIAny("/tts-send", payload)
}

func (s *Server) handleReply(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	args := req.GetArguments()

	chatJID, _ := args["chat_jid"].(string)
	messageID, _ := args["message_id"].(string)
	message, _ := args["message"].(string)
	mediaPath, _ := args["media_path"].(string)

	if chatJID == "" || messageID == "" || message == "" {
		return mcp.NewToolResultError("chat_jid, message_id, and message are required"), nil
	}

	payload := map[string]string{
		"chat_jid":   chatJID,
		"message_id": messageID,
		"message":    message,
	}
	if mediaPath != "" {
		payload["media_path"] = mediaPath
	}

	return s.postAPI("/reply", payload)
}

func (s *Server) handleReact(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	args := req.GetArguments()

	chatJID, _ := args["chat_jid"].(string)
	messageID, _ := args["message_id"].(string)
	emoji, _ := args["emoji"].(string)

	if chatJID == "" || messageID == "" || emoji == "" {
		return mcp.NewToolResultError("chat_jid, message_id, and emoji are required"), nil
	}

	return s.postAPI("/react", map[string]string{
		"chat_jid":   chatJID,
		"message_id": messageID,
		"emoji":      emoji,
	})
}

func (s *Server) handleMention(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	args := req.GetArguments()
	jid, _ := args["jid"].(string)
	message, _ := args["message"].(string)
	phonesStr, _ := args["mentioned_phones"].(string)
	if jid == "" || message == "" || phonesStr == "" {
		return mcp.NewToolResultError("jid, message, and mentioned_phones are required"), nil
	}

	phones := splitAndTrim(phonesStr)
	mentionedJIDs := make([]string, 0, len(phones))
	for _, phone := range phones {
		// Try LID first, fall back to s.whatsapp.net JID
		var lid string
		err := s.db.QueryRowContext(ctx,
			`SELECT lid FROM contacts WHERE jid = ? OR jid LIKE ? LIMIT 1`,
			phone+"@s.whatsapp.net", phone+"%@s.whatsapp.net",
		).Scan(&lid)
		if err == nil && lid != "" {
			mentionedJIDs = append(mentionedJIDs, lid+"@lid")
		} else {
			mentionedJIDs = append(mentionedJIDs, phone+"@s.whatsapp.net")
		}
	}

	return s.postAPIAny("/mention", map[string]interface{}{
		"chat_jid":       jid,
		"message":        message,
		"mentioned_jids": mentionedJIDs,
	})
}

func (s *Server) handleDelete(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	args := req.GetArguments()
	chatJID, _ := args["chat_jid"].(string)
	messageID, _ := args["message_id"].(string)
	if chatJID == "" || messageID == "" {
		return mcp.NewToolResultError("chat_jid and message_id are required"), nil
	}
	return s.postAPIAny(fmt.Sprintf("/messages/%s/revoke", messageID), map[string]string{
		"chat_jid": chatJID,
	})
}

func (s *Server) handleEdit(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	args := req.GetArguments()
	chatJID, _ := args["chat_jid"].(string)
	messageID, _ := args["message_id"].(string)
	newText, _ := args["new_text"].(string)
	if chatJID == "" || messageID == "" || newText == "" {
		return mcp.NewToolResultError("chat_jid, message_id, and new_text are required"), nil
	}
	return s.postAPIAny(fmt.Sprintf("/messages/%s/edit", messageID), map[string]string{
		"chat_jid": chatJID,
		"new_text": newText,
	})
}

func (s *Server) handleMarkRead(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	args := req.GetArguments()

	chatJID, _ := args["chat_jid"].(string)
	messageIDsStr, _ := args["message_ids"].(string)

	if chatJID == "" || messageIDsStr == "" {
		return mcp.NewToolResultError("chat_jid and message_ids are required"), nil
	}

	var ids []string
	for _, id := range splitAndTrim(messageIDsStr) {
		if id != "" {
			ids = append(ids, id)
		}
	}

	payload := map[string]any{
		"chat_jid":    chatJID,
		"message_ids": ids,
	}

	return s.postAPIAny("/messages/mark-read", payload)
}

// ── REST API helpers ────────────────────────────────────────────────

func (s *Server) getAPI(path string) (*mcp.CallToolResult, error) {
	resp, err := http.Get(s.apiURL + path)
	if err != nil {
		return mcp.NewToolResultError(fmt.Sprintf("bridge unreachable at %s: %v", s.apiURL, err)), nil
	}
	defer resp.Body.Close()
	respBody, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= 400 {
		return mcp.NewToolResultError(fmt.Sprintf("bridge returned %d: %s", resp.StatusCode, string(respBody))), nil
	}
	return mcp.NewToolResultText(string(respBody)), nil
}

func (s *Server) postAPI(path string, payload map[string]string) (*mcp.CallToolResult, error) {
	return s.postAPIAny(path, payload)
}

func (s *Server) postAPIAny(path string, payload any) (*mcp.CallToolResult, error) {
	return s.postAPIAccept(path, payload)
}

func (s *Server) postAPIAccept(path string, payload any, accept ...int) (*mcp.CallToolResult, error) {
	body, err := json.Marshal(payload)
	if err != nil {
		return mcp.NewToolResultError(fmt.Sprintf("marshal error: %v", err)), nil
	}

	url := s.apiURL + path
	resp, err := http.Post(url, "application/json", bytes.NewReader(body))
	if err != nil {
		return mcp.NewToolResultError(fmt.Sprintf("bridge unreachable at %s: %v", s.apiURL, err)), nil
	}
	defer resp.Body.Close()

	respBody, _ := io.ReadAll(resp.Body)

	if resp.StatusCode >= 400 && !containsStatus(accept, resp.StatusCode) {
		return mcp.NewToolResultError(fmt.Sprintf("bridge returned %d: %s", resp.StatusCode, string(respBody))), nil
	}

	return mcp.NewToolResultText(string(respBody)), nil
}

func containsStatus(codes []int, code int) bool {
	for _, c := range codes {
		if c == code {
			return true
		}
	}
	return false
}

func splitAndTrim(s string) []string {
	parts := make([]string, 0)
	for _, p := range bytes.Split([]byte(s), []byte(",")) {
		trimmed := bytes.TrimSpace(p)
		if len(trimmed) > 0 {
			parts = append(parts, string(trimmed))
		}
	}
	return parts
}

// ── Reply in my style ───────────────────────────────────────────────

func toolDraftReplies() mcp.Tool {
	return mcp.NewTool("wa_draft_replies",
		mcp.WithDescription("Draft replies for one chat in the user's OWN writing style (their length, words, emoji, no full stops if they use none). "+
			"Returns {drafts:[{text, style, reason, quote_msg_id, quote_preview, warnings}], needs_you, stats_summary}. "+
			"RULES: ALWAYS show the drafts to the user and get their OK before calling wa_reply. "+
			"Never send a draft that has warnings. Never send anything when needs_you is set: tell the user why (needs_you.reason) and show needs_you.options. "+
			"Send an approved draft with wa_reply (message_id = quote_msg_id). Hidden and archived chats are refused."),
		mcp.WithString("chat_jid", mcp.Required(), mcp.Description("Chat JID to draft for")),
		mcp.WithString("instruction", mcp.Description("Optional: what the user wants to say, or a fix like 'shorter' or 'say no politely'")),
		mcp.WithToolAnnotation(mcp.ToolAnnotation{
			ReadOnlyHint:    mcp.ToBoolPtr(false),
			DestructiveHint: mcp.ToBoolPtr(false),
		}),
	)
}

func (s *Server) handleDraftReplies(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	args := req.GetArguments()
	chatJID, _ := args["chat_jid"].(string)
	if chatJID == "" {
		return mcp.NewToolResultError("chat_jid is required"), nil
	}
	payload := map[string]any{}
	if ins, _ := args["instruction"].(string); ins != "" {
		payload["instruction"] = ins
	}
	return s.postAPIAny("/chats/"+url.PathEscape(chatJID)+"/draft-replies", payload)
}
