// Package scaffold writes a fresh, valid illion folder for `illion new`.
package scaffold

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"text/template"
	"time"
)

type data struct {
	Name     string
	Today    string
	Tomorrow string
}

var files = map[string]string{
	"illion.xml": `<?xml version="1.0" encoding="UTF-8"?>
<!--
  {{.Name}} - game settings.
  Tier names, points and thresholds are all yours to change.
-->
<illion name="{{.Name}}"
        tagline="Name something rare."
        timezone="UTC"
        start="{{.Today}}"
        url="">

  <!-- guessesPerQuestion: answers per question. timeLimit: seconds per question (0 = untimed). -->
  <rules guessesPerQuestion="1" timeLimit="0"/>

  <!--
    minShare: an answer lands in the first tier whose minShare it reaches, where
    share = estimated fraction of players who'd give that answer.
    The elite tier is never picked by share alone: it needs merit (see <elite>)
    or a human. maxShare: above this share an answer can't be elite.
  -->
  <tiers>
    <tier id="common"   label="Common"   points="10"  minShare="0.06"/>
    <tier id="uncommon" label="Uncommon" points="30"  minShare="0.02"/>
    <tier id="rare"     label="Rare"     points="60"  minShare="0.007"/>
    <tier id="deep"     label="Deep Cut" points="85"  minShare="0"/>
    <tier id="elite"    label="Elite"    points="100" elite="true" maxShare="0.02"/>
  </tiers>

  <!--
    source="wikimedia-pageviews": autofill estimates rarity from how often each
    answer's Wikipedia article is read. source="manual": you set every tier.
  -->
  <rarity source="wikimedia-pageviews" project="en.wikipedia" months="12">
    <!-- strategy="sitelinks": suggest obscure answers covered by many languages' Wikipedias as elite. -->
    <elite strategy="sitelinks" max="3" minSitelinks="15"/>
    <!-- enabled="true" lets real player answers move tiers once minPlayers have answered. -->
    <playerData enabled="false" priorWeight="50" minPlayers="20"/>
  </rarity>
</illion>
`,
	"theme.xml": `<?xml version="1.0" encoding="UTF-8"?>
<!-- How {{.Name}} looks. Colours must be hex. -->
<theme>
  <logo emoji="✨"/>
  <fonts heading="system-ui, sans-serif" body="system-ui, sans-serif"/>
  <colors>
    <light background="#f7f7f5" surface="#ffffff" text="#1b1b1f" muted="#64646e" border="#e2e2e6"
           accent="#3d5afe" accentText="#ffffff" good="#1f9d55" bad="#d64545"/>
    <dark  background="#111114" surface="#1c1c21" text="#f1f1f4" muted="#a0a0ab" border="#2e2e36"
           accent="#8c9eff" accentText="#111114" good="#4cd38a" bad="#ff7a7a"/>
  </colors>
  <tiers>
    <tier id="common"   color="#9aa0a6" emoji="⬜"/>
    <tier id="uncommon" color="#4caf50" emoji="🟩"/>
    <tier id="rare"     color="#2196f3" emoji="🟦"/>
    <tier id="deep"     color="#9c27b0" emoji="🟪"/>
    <tier id="elite"    color="#ffb300" emoji="🌟"/>
  </tiers>
  <share miss="❌"/>
</theme>
`,
	"questions.xml": `<?xml version="1.0" encoding="UTF-8"?>
<!--
  Schedule one <day> per date. Each question lists its valid answers as
  <candidate>s; set wiki="..." when the best Wikipedia article for the answer
  *in this question's context* has a different title.
  Then run: illion autofill --dir <this folder>
-->
<questions>
  <day date="{{.Today}}">
    <question id="planets">
      <prompt>Name a planet in our solar system</prompt>
      <candidates>
        <candidate>Mercury</candidate>
        <candidate>Venus</candidate>
        <candidate>Earth</candidate>
        <candidate>Mars</candidate>
        <candidate>Jupiter</candidate>
        <candidate>Saturn</candidate>
        <candidate>Uranus</candidate>
        <candidate>Neptune</candidate>
      </candidates>
    </question>
  </day>
</questions>
`,
}

// Create writes a new illion into dir, which must not exist or be empty.
func Create(dir, name string, now time.Time) error {
	if entries, err := os.ReadDir(dir); err == nil && len(entries) > 0 {
		return fmt.Errorf("%s already exists and isn't empty", dir)
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := os.MkdirAll(filepath.Join(dir, "answers"), 0o755); err != nil {
		return err
	}
	esc := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;")
	d := data{Name: esc.Replace(name), Today: now.Format("2006-01-02"), Tomorrow: now.AddDate(0, 0, 1).Format("2006-01-02")}
	for file, body := range files {
		t := template.Must(template.New(file).Parse(body))
		var buf bytes.Buffer
		if err := t.Execute(&buf, d); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(dir, file), buf.Bytes(), 0o644); err != nil {
			return err
		}
	}
	return nil
}
