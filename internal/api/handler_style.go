package api

import (
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"whatsapp-bridge-v2/internal/db"
	"whatsapp-bridge-v2/internal/style"
)

// Endpoints for "reply in my style": the style of one chat, the global
// settings, corrections and the draft checker.

// handleChatStyle: the style of one chat and the facts about the person.
//
//	GET /api/v2/chats/{jid}/style -> {stats, person, corrections}
//	PUT /api/v2/chats/{jid}/style  body: any of {gender, nickname, relation, private, auto_reply} -> {person}
func (s *Server) handleChatStyle(w http.ResponseWriter, r *http.Request, jid string) {
	if jid == "" {
		jsonError(w, 400, "jid required")
		return
	}
	if !s.guardChatAccess(w, r, jid) {
		return
	}
	switch r.Method {
	case http.MethodGet:
		person, err := s.store.GetChatStyle(jid)
		if err != nil {
			jsonError(w, 500, err.Error())
			return
		}
		corr, _ := s.store.ListChatCorrections(jid)
		jsonOK(w, map[string]any{"stats": s.chatStyleStats(jid), "person": person, "corrections": corr})
	case http.MethodPut:
		var patch db.StylePersonPatch
		if err := decodeJSON(r, &patch); err != nil {
			jsonError(w, 400, "bad JSON")
			return
		}
		if patch.Gender != nil {
			g := strings.ToLower(strings.TrimSpace(*patch.Gender))
			if g != "" && g != "male" && g != "female" {
				jsonError(w, 400, `gender must be "", "male" or "female"`)
				return
			}
			patch.Gender = &g
		}
		person, err := s.store.UpdateChatStyle(jid, patch)
		if err != nil {
			jsonError(w, 500, err.Error())
			return
		}
		jsonOK(w, map[string]any{"person": person})
	default:
		methodNotAllowed(w)
	}
}

// handleStyle routes /api/v2/style and /api/v2/style/...
//
//	GET  /style                   -> settings
//	PUT  /style                   body: any of {about, auto_enabled, voice_id, voice_model, voice_tag, voice_fatha_ta} -> settings
//	GET  /style/voices            -> {voices: [{voice_id, name, category}]}
//	POST /style/corrections       body {chat_jid?, text} -> Correction
//	DELETE /style/corrections/{id} -> {ok: true}
//	POST /style/check             body {chat_jid, text, howto?} -> {warnings}
func (s *Server) handleStyle(w http.ResponseWriter, r *http.Request) {
	sub := strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/v2/style"), "/")
	switch {
	case sub == "":
		s.handleStyleSettings(w, r)
	case sub == "corrections":
		s.handleStyleCorrectionAdd(w, r)
	case strings.HasPrefix(sub, "corrections/"):
		s.handleStyleCorrectionDelete(w, r, strings.TrimPrefix(sub, "corrections/"))
	case sub == "check":
		s.handleStyleCheck(w, r)
	case sub == "voices":
		s.handleStyleVoices(w, r)
	default:
		jsonError(w, 404, "not found")
	}
}

func (s *Server) handleStyleSettings(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
	case http.MethodPut:
		var body struct {
			About       *string `json:"about"`
			AutoEnabled *bool   `json:"auto_enabled"`
			VoiceID     *string `json:"voice_id"`
			VoiceModel  *string `json:"voice_model"`
			VoiceTag    *string `json:"voice_tag"`
			FathaTa     *bool   `json:"voice_fatha_ta"`
		}
		if err := decodeJSON(r, &body); err != nil {
			jsonError(w, 400, "bad JSON")
			return
		}
		if body.About != nil {
			if err := s.store.SetStyleAbout(*body.About); err != nil {
				jsonError(w, 500, err.Error())
				return
			}
		}
		if body.AutoEnabled != nil {
			if err := s.store.SetAutoReplyEnabled(*body.AutoEnabled); err != nil {
				jsonError(w, 500, err.Error())
				return
			}
		}
		if body.VoiceTag != nil {
			tag := strings.TrimSpace(*body.VoiceTag)
			if len([]rune(tag)) > 120 || strings.ContainsAny(tag, "[]\n\r") {
				jsonError(w, 400, "voice_tag: at most 120 characters, no [ ] and no new lines")
				return
			}
			if err := s.store.PutSyncState(styleVoiceTagKey, tag); err != nil {
				jsonError(w, 500, err.Error())
				return
			}
		}
		if body.FathaTa != nil {
			v := "0"
			if *body.FathaTa {
				v = "1"
			}
			if err := s.store.PutSyncState(styleVoiceFathaTaKey, v); err != nil {
				jsonError(w, 500, err.Error())
				return
			}
		}
		for key, v := range map[string]*string{styleVoiceIDKey: body.VoiceID, styleVoiceModelKey: body.VoiceModel} {
			if v == nil {
				continue
			}
			val := strings.TrimSpace(*v)
			if !voiceSettingRe.MatchString(val) {
				jsonError(w, 400, "voice_id and voice_model may only have letters, digits, _ and -")
				return
			}
			if err := s.store.PutSyncState(key, val); err != nil {
				jsonError(w, 500, err.Error())
				return
			}
		}
	default:
		methodNotAllowed(w)
		return
	}
	jsonOK(w, s.styleSettings(r))
}

// styleSettings is the shape GET /style and PUT /style return. Corrections
// and auto chats of locked hidden chats are left out.
func (s *Server) styleSettings(r *http.Request) map[string]any {
	type autoChat struct {
		JID  string `json:"jid"`
		Name string `json:"name"`
	}
	corr := []db.Correction{}
	all, _ := s.store.ListStyleCorrections()
	for _, c := range all {
		if c.ChatJID == "" || s.canAccessChat(r, c.ChatJID) {
			corr = append(corr, c)
		}
	}
	chats := []autoChat{}
	jids, _ := s.store.AutoReplyChatJIDs()
	for _, j := range jids {
		if s.canAccessChat(r, j) {
			chats = append(chats, autoChat{JID: j, Name: s.store.ChatName(j)})
		}
	}
	return map[string]any{
		"about":          s.store.StyleAbout(),
		"auto_enabled":   s.store.AutoReplyEnabled(),
		"tts_ready":      s.ttsReady(),
		"voice_id":       s.voiceID(),
		"voice_model":    s.voiceModel(),
		"voice_engine":   s.voiceEngine(),
		"voice_tag":      s.voiceTag(),
		"voice_fatha_ta": s.voiceFathaTa(),
		"corrections":    corr,
		"auto_chats":     chats,
	}
}

// ttsReady: voice notes need a voice id. With no API key the ElevenLabs
// connector is used; we assume it is there, and errors show when a voice
// note is made.
func (s *Server) ttsReady() bool {
	return s.voiceID() != ""
}

// voiceSettingRe: a voice id or model name. Empty clears the setting.
var voiceSettingRe = regexp.MustCompile(`^[A-Za-z0-9_-]{0,64}$`)

// handleStyleVoices lists the voices the user can pick in Settings.
//
//	GET /api/v2/style/voices -> {voices: [{voice_id, name, category}]}
func (s *Server) handleStyleVoices(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		methodNotAllowed(w)
		return
	}
	voices, err := s.listVoices(r.Context())
	if err != nil {
		jsonError(w, 502, err.Error())
		return
	}
	jsonOK(w, map[string]any{"voices": voices})
}

func (s *Server) handleStyleCorrectionAdd(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w)
		return
	}
	var body struct {
		ChatJID string `json:"chat_jid"`
		Text    string `json:"text"`
	}
	if err := decodeJSON(r, &body); err != nil {
		jsonError(w, 400, "bad JSON")
		return
	}
	if strings.TrimSpace(body.Text) == "" {
		jsonError(w, 400, "text required")
		return
	}
	if body.ChatJID != "" && !s.guardChatAccess(w, r, body.ChatJID) {
		return
	}
	c, err := s.store.AddStyleCorrection(body.ChatJID, body.Text)
	if err != nil {
		jsonError(w, 500, err.Error())
		return
	}
	jsonOK(w, c)
}

func (s *Server) handleStyleCorrectionDelete(w http.ResponseWriter, r *http.Request, idStr string) {
	if r.Method != http.MethodDelete {
		methodNotAllowed(w)
		return
	}
	id, err := strconv.ParseInt(idStr, 10, 64)
	if err != nil || id <= 0 {
		jsonError(w, 400, "bad id")
		return
	}
	if err := s.store.DeleteStyleCorrection(id); err != nil {
		jsonError(w, 500, err.Error())
		return
	}
	jsonOK(w, map[string]bool{"ok": true})
}

// handleStyleCheck runs the style checker on a text, using the stats of
// the chat when chat_jid is given.
func (s *Server) handleStyleCheck(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w)
		return
	}
	var body struct {
		ChatJID string `json:"chat_jid"`
		Text    string `json:"text"`
		Howto   bool   `json:"howto"`
	}
	if err := decodeJSON(r, &body); err != nil {
		jsonError(w, 400, "bad JSON")
		return
	}
	var st style.Stats
	var gender string
	if body.ChatJID != "" {
		if !s.guardChatAccess(w, r, body.ChatJID) {
			return
		}
		st = s.chatStyleStats(body.ChatJID)
		p, _ := s.store.GetChatStyle(body.ChatJID)
		gender = p.Gender
	}
	jsonOK(w, map[string]any{"warnings": style.Check(body.Text, st, style.Opts{Gender: gender, Howto: body.Howto})})
}
