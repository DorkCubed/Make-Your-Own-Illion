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
	out, done, err := schedulePool([]byte(poolXML), []string{"2030-01-01", "2030-01-02", "2030-01-03"}, 2, false)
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
	out, done, err := schedulePool([]byte(poolXML), []string{"2030-01-01"}, 1, false)
	if err != nil || len(done) != 0 || string(out) != poolXML {
		t.Fatalf("expected no change: %v %v", done, err)
	}
}

func TestSchedulePartialDay(t *testing.T) {
	_, done, err := schedulePool([]byte(poolXML), []string{"2030-01-02", "2030-01-03"}, 2, true)
	if err != nil {
		t.Fatal(err)
	}
	// p1+p2 on the 2nd, and the leftover p3 isn't stranded.
	if len(done) != 2 || strings.Join(done[1].Questions, ",") != "p3" {
		t.Fatalf("done = %+v", done)
	}
}

func TestAppendToPool(t *testing.T) {
	q := Question{Prompt: "Name a <tricky> \"thing\"", Hint: "Any", Contexts: []string{"Things"},
		Candidates: []Candidate{{Name: "A & B", Wiki: "A and B"}, {Name: "C", Aliases: "See|Sea"}}}
	out, added, err := appendToPool([]byte(poolXML), q)
	if err != nil {
		t.Fatal(err)
	}
	if added.ID != "name-a-tricky-thing" {
		t.Errorf("id = %q", added.ID)
	}
	var qf QuestionsFile
	if err := xml.NewDecoder(bytes.NewReader(out)).Decode(&qf); err != nil {
		t.Fatalf("invalid XML: %v\n%s", err, out)
	}
	last := qf.Pool[len(qf.Pool)-1]
	if len(qf.Pool) != 4 || last.Prompt != q.Prompt || last.Candidates[0].Name != "A & B" || last.Candidates[0].Wiki != "A and B" ||
		last.Candidates[1].Aliases != "See|Sea" || last.Contexts[0] != "Things" {
		t.Fatalf("pool = %+v", qf.Pool)
	}
	// Same prompt again gets a unique id; a file without a pool gets one.
	out2, again, _ := appendToPool(out, q)
	if again.ID != "name-a-tricky-thing-2" {
		t.Errorf("second id = %q", again.ID)
	}
	_ = out2
	noPool := "<questions>\n  <day date=\"2030-01-01\"><question id=\"a\"><prompt>A</prompt></question></day>\n</questions>\n"
	out3, _, err := appendToPool([]byte(noPool), Question{Prompt: "New one"})
	if err != nil {
		t.Fatal(err)
	}
	var fresh QuestionsFile
	if err := xml.NewDecoder(bytes.NewReader(out3)).Decode(&fresh); err != nil || len(fresh.Pool) != 1 {
		t.Fatalf("no-pool file: %v\n%s", err, out3)
	}
}

func TestQuestionRunway(t *testing.T) {
	ill := &Illion{Config: Config{Schedule: Schedule{Questions: 2}}}
	ill.Questions.Days = []Day{{Date: "2030-01-01"}, {Date: "2030-01-02"}, {Date: "2030-01-05"}}
	if days, last := ill.QuestionRunway("2030-01-01"); days != 2 || last != "2030-01-02" {
		t.Errorf("no pool: %d %s", days, last)
	}
	// Three pool questions at two a day fill the 3rd and (a short) 4th, which
	// joins up with the scheduled 5th.
	ill.Questions.Pool = []Question{{ID: "a"}, {ID: "b"}, {ID: "c"}}
	if days, last := ill.QuestionRunway("2030-01-01"); days != 5 || last != "2030-01-05" {
		t.Errorf("with pool: %d %s", days, last)
	}
	if days, _ := ill.QuestionRunway("2030-02-01"); days != 2 {
		t.Errorf("past the schedule, only the pool counts: %d", days)
	}
}
