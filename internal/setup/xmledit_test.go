package setup

import (
	"strings"
	"testing"
)

const doc = `<?xml version="1.0"?>
<!-- see <rules timeLimit="1"> in the docs -->
<illion name="Old" tagline='Hi'>
  <!-- comment -->
  <rules answersPerQuestion="1" timeLimit="30"/>
  <ui lang="en"/>
</illion>
`

func TestSetAttr(t *testing.T) {
	out, ok, err := SetAttr([]byte(doc), "rules", "timeLimit", "45")
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	s := string(out)
	if !strings.Contains(s, `<rules answersPerQuestion="1" timeLimit="45"/>`) || !strings.Contains(s, `<!-- see <rules timeLimit="1"> in the docs -->`) {
		t.Fatalf("got:\n%s", s)
	}
	out, _, _ = SetAttr(out, "illion", "name", `Quiz "&" Co`)
	out, _, _ = SetAttr(out, "illion", "url", "https://x.example/")
	out, _, _ = SetAttr(out, "illion", "tagline", "New")
	s = string(out)
	if !strings.Contains(s, `<illion name="Quiz &quot;&amp;&quot; Co" tagline="New" url="https://x.example/">`) {
		t.Fatalf("got:\n%s", s)
	}
	if GetAttr(out, "illion", "name") != `Quiz "&" Co` || GetAttr(out, "rules", "timeLimit") != "45" {
		t.Fatal("GetAttr")
	}
	out, err = SetOrInsert(out, "illion", "schedule", "questions", "4")
	if err != nil || !strings.Contains(string(out), "  <schedule questions=\"4\"/>\n</illion>") {
		t.Fatalf("insert:\n%s", out)
	}
	out, _ = SetOrInsert(out, "illion", "ui", "lang", "pt")
	if !strings.Contains(string(out), `<ui lang="pt"/>`) {
		t.Fatalf("set existing:\n%s", out)
	}
}
