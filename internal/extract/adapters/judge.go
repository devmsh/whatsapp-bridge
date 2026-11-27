package adapters

import (
	"strconv"
	"strings"

	"whatsapp-bridge-v2/internal/extract"
)

// judgeUser lays out the themes for the second opinion, numbered, with their
// items and the conversation under them so a verdict can be read in context.
func judgeUser(in extract.JudgeInput) string {
	var b strings.Builder
	b.WriteString("Themes to check:\n")
	for i, it := range in.Items {
		b.WriteString(strconv.Itoa(i))
		b.WriteString(". ")
		b.WriteString(it.Title)
		if it.Direction != "" {
			b.WriteString(" [" + it.Direction + "]")
		}
		b.WriteString("\n")
		for _, x := range it.Items {
			b.WriteString("   - " + x + "\n")
		}
		b.WriteString("   first said in: ")
		b.WriteString(it.Evidence)
		b.WriteString("\n")
	}
	b.WriteString("\nThe conversation they came from:\n\n")
	b.WriteString(in.Chunk.Rendered)
	return b.String()
}

// extractUser is the user message for Extract: the open themes the model may
// add to, then the slice itself.
func extractUser(in extract.ExtractInput) string {
	var b strings.Builder
	if len(in.OpenThemes) > 0 {
		b.WriteString("Open themes in this chat (add new items with their theme_id):\n")
		for _, t := range in.OpenThemes {
			b.WriteString("- theme_id " + strconv.FormatInt(t.ID, 10) + ": " + t.Title + "\n")
			for i, x := range t.Items {
				if i == 5 {
					b.WriteString("    - …\n")
					break
				}
				b.WriteString("    - " + x + "\n")
			}
		}
		b.WriteString("\n")
	} else {
		b.WriteString("Open themes in this chat: none.\n\n")
	}
	b.WriteString("Conversation slice:\n\n")
	b.WriteString(in.Chunk.Rendered)
	return b.String()
}
