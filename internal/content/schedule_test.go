package content

import (
	"bytes"
	"encoding/xml"
	"strings"
	"testing"
)

const poolXML = `<?xml version="1.0" encoding="UTF-8"?>
<!-- my schedule -->
<questions>
  <day date="2030-01-01">
    <question id="a"><prompt>A</prompt></question>
  </day>

  <!-- unscheduled questions -->
  <pool>
    <question id="p1">
      <prompt>P1</prompt>
      <candidates><candidate>X</candidate></candidates>
    </question>
    <question id="p2"><prompt>P2</prompt></question>
    <question id="p3"><prompt>P3</prompt></question>
  </pool>
</questions>
`

func TestSchedulePool(t *testing.T) {
	out, done, err := schedulePool([]byte(poolXML), []string{"2030-01-01", "2030-01-02", "2030-01-03"}, 2)
	if err != nil {
		t.Fatal(err)
	}
	// 01-01 is taken, 01-02 gets p1+p2, 01-03 would need 2 but only p3 is left.
	if len(done) != 1 || done[0].Date != "2030-01-02" || strings.Join(done[0].Questions, ",") != "p1,p2" {
		t.Fatalf("done = %+v", done)
	}
	var qf QuestionsFile
	if err := xml.NewDecoder(bytes.NewReader(out)).Decode(&qf); err != nil {
		t.Fatalf("output isn't valid XML: %v\n%s", err, out)
	}
	if len(qf.Days) != 2 || qf.Days[1].Date != "2030-01-02" || len(qf.Days[1].Questions) != 2 {
		t.Fatalf("days = %+v", qf.Days)
	}
	if qf.Days[1].Questions[0].Candidates[0].Name != "X" {
		t.Errorf("question content wasn't carried over")
	}
	if len(qf.Pool) != 1 || qf.Pool[0].ID != "p3" {
		t.Errorf("pool = %+v", qf.Pool)
	}
	for _, keep := range []string{"<!-- my schedule -->", "<!-- unscheduled questions -->"} {
		if !strings.Contains(string(out), keep) {
			t.Errorf("lost %q", keep)
		}
	}
	if strings.Contains(string(out), "\n\n\n") {
		t.Errorf("left blank lines behind:\n%s", out)
	}
}

func TestSchedulePoolNothingToDo(t *testing.T) {
	out, done, err := schedulePool([]byte(poolXML), []string{"2030-01-01"}, 1)
	if err != nil || len(done) != 0 || string(out) != poolXML {
		t.Fatalf("expected no change: %v %v", done, err)
	}
}
