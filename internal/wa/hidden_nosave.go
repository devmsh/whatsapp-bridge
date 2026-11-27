package wa

import (
	"go.mau.fi/whatsmeow/types"

	"whatsapp-bridge-v2/internal/db"
)

// hiddenNoSaveKey is the sync_state key that keeps the "don't save hidden
// chats" switch across restarts.
const hiddenNoSaveKey = "hidden_no_save"

// InitHiddenNoSave reads the saved switch. Off when it was never set.
func (c *Client) InitHiddenNoSave() {
	v, _, _ := c.Store.GetSyncState(hiddenNoSaveKey)
	c.noSaveHidden.Store(v == "1")
}

// HiddenNoSave reports whether hidden chats are kept out of the database.
func (c *Client) HiddenNoSave() bool { return c.noSaveHidden.Load() }

// SetHiddenNoSave turns the switch on or off and saves it. It does not delete
// anything: the caller purges old content when it turns the switch on.
func (c *Client) SetHiddenNoSave(on bool) error {
	v := "0"
	if on {
		v = "1"
	}
	if err := c.Store.PutSyncState(hiddenNoSaveKey, v); err != nil {
		return err
	}
	c.noSaveHidden.Store(on)
	return nil
}

// ChatJIDForms returns every JID form a chat may be stored under: the JID
// itself plus its phone or LID twin, when one is known.
func (c *Client) ChatJIDForms(jid string) []string {
	out := []string{jid}
	if c.WA == nil || c.WA.Store == nil || c.WA.Store.LIDs == nil {
		return out
	}
	if lid := c.ResolveLIDForJID(jid); lid != "" {
		out = append(out, lid)
	} else if pn := c.ResolvePhoneForLID(jid); pn != "" {
		out = append(out, pn)
	}
	return out
}

// skipHiddenChat reports whether an event for this chat must not be saved:
// the switch is on and the chat is hidden under any of its JID forms.
// raw is the chat as WhatsApp sent it; resolved is the form we store.
func (c *Client) skipHiddenChat(raw types.JID, resolved string) bool {
	if !c.noSaveHidden.Load() {
		return false
	}
	seen := map[string]bool{}
	for _, j := range append([]string{resolved, raw.String()}, c.ChatJIDForms(resolved)...) {
		if j == "" || seen[j] {
			continue
		}
		seen[j] = true
		if c.Store.IsChatHidden(j) {
			return true
		}
	}
	return false
}

// storeGroupParticipant saves a group member, unless the group is hidden and
// "don't save hidden chats" is on. Every member write in this package goes
// through here, so a hidden group's member list is not filled back in by the
// startup group sync or a live group event.
func (c *Client) storeGroupParticipant(p *db.GroupParticipant) error {
	if g, err := types.ParseJID(p.GroupJID); err == nil && c.skipHiddenChat(g, p.GroupJID) {
		return nil
	}
	return c.Store.StoreGroupParticipant(p)
}
