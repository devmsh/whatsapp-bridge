package adapters

import (
	"strings"
	"testing"

	"whatsapp-bridge-v2/internal/extract"
)

// TestClientPromptOnlyInClientChat — the client block and the team_client
// kind reach the model only for a client chat.
func TestClientPromptOnlyInClientChat(t *testing.T) {
	plain := extractSystemFor(extract.ExtractInput{ChatName: "Team", IsGroup: true})
	client := extractSystemFor(extract.ExtractInput{ChatName: "Client", IsGroup: true, IsClientChat: true})
	if strings.Contains(plain, "team_client") || !strings.Contains(plain, "ONLY TWO KINDS") {
		t.Errorf("a normal chat must get the two-kinds prompt only")
	}
	if !strings.Contains(client, "THIS IS A CLIENT CHAT") || !strings.Contains(client, "team_client") {
		t.Errorf("a client chat must get the client block")
	}
	if strings.Contains(plain, "%!") || strings.Contains(client, "%!") {
		t.Errorf("bad format verbs in the prompt")
	}

	enum := func(s map[string]any) []string {
		th := s["properties"].(map[string]any)["themes"].(map[string]any)
		p := th["items"].(map[string]any)["properties"].(map[string]any)
		return p["direction"].(map[string]any)["enum"].([]string)
	}
	if got := enum(extractSchemaFor(false)); len(got) != 2 {
		t.Errorf("normal schema enum = %v", got)
	}
	if got := enum(extractSchemaFor(true)); len(got) != 3 || got[2] != "team_client" {
		t.Errorf("client schema enum = %v", got)
	}

	j := themeJudgeSystem(extract.JudgeInput{Items: []extract.JudgeItem{{Direction: extract.DirOnMe}}})
	jc := themeJudgeSystem(extract.JudgeInput{Items: []extract.JudgeItem{{Direction: extract.DirTeamClient}}})
	if strings.Contains(j, "team_client") || !strings.Contains(jc, "team_client") {
		t.Errorf("the judge note must come only with a team_client theme")
	}
	if strings.Contains(j, "%!") || strings.Contains(jc, "%!") {
		t.Errorf("bad format verbs in the judge prompt")
	}
}

// TestCompletionListShowsEachTaskMessages — with several tasks open, the model
// needs to see which messages belong to which task to match a reply to it.
func TestCompletionListShowsEachTaskMessages(t *testing.T) {
	got := taskMessageRefs(extract.OpenTask{ID: 2, OriginMessageID: "R2", MessageIDs: []string{"R2", "U2"}})
	if got != "#R2 #U2" {
		t.Fatalf("refs = %q, want %q", got, "#R2 #U2")
	}
	if !strings.Contains(completionSystem, "SEVERAL TASKS ARE OPEN AT ONCE") {
		t.Fatal("the completion prompt lost its rule for chats with several open tasks")
	}
}

// TestCompletionCountsADeliveredFile — the owner sending the task's file is
// the news that it is done, even with no "done" word. The rule must stay in
// the prompt, with its limits.
func TestCompletionCountsADeliveredFile(t *testing.T) {
	for _, want := range []string{"DELIVERS the work", "[document:name.pdf]", "is NOT a\ncompletion"} {
		if !strings.Contains(completionSystem, want) {
			t.Errorf("the completion prompt lost %q", want)
		}
	}
}

// TestPromptsKeepTheNotYetAndHandOffRules — a mixed "done, but not yet"
// message must not read as a completion, and a request handed off to a
// coordinator is not the owner's reminder.
func TestPromptsKeepTheNotYetAndHandOffRules(t *testing.T) {
	if !strings.Contains(completionSystem, "A promise to do it later is not a\ncompletion") ||
		!strings.Contains(completionSystem, "Read the WHOLE message") {
		t.Error("the completion prompt lost its not-yet rule")
	}
	j := themeJudgeSystem(extract.JudgeInput{Items: []extract.JudgeItem{{Direction: extract.DirAskedByMe}}})
	if !strings.Contains(j, "بالتنسيق مع X") {
		t.Error("the judge prompt lost its hand-off rule")
	}
}
