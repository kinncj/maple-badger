package herdr

import "testing"

func TestParse(t *testing.T) {
	out := []byte(`{"id":"cli:agent:list","result":{"agents":[{"agent":"copilot","agent_session":{"value":"abc"},"agent_status":"blocked","cwd":"/private/tmp/github-herdr","pane_id":"w8:p1","terminal_title_stripped":"Fixing tests"}],"type":"agent_list"}}`)
	got, err := Parse(out)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Key != "herdr:w8:p1" || got[0].Agent != "copilot - github-herdr" || got[0].State != "blocked" || got[0].SessionID != "abc" {
		t.Fatalf("got %+v", got)
	}
}
