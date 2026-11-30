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
  {{.Name}} - game settings. Tier names, points and boundaries are all yours.
-->
<illion name="{{.Name}}"
        tagline="Name something rare."
        timezone="UTC"
        start="{{.Today}}"
        url="">

  <!--
    answersPerQuestion: valid answers that score per question.
    maxAttempts: tries per question (0 = unlimited: wrong answers cost nothing).
    timeLimit: seconds per question (0 = untimed); the clock pauses while an
               answer is being checked.
  -->
  <rules answersPerQuestion="1" maxAttempts="0" timeLimit="30"/>

  <!--
    rarity = % of players who'd give a MORE popular answer (0 = the most
    popular). An answer gets the tier with the highest minRarity it reaches.
    Elite needs merit (see <elite>) or a human; minRarity is how obscure it must stay.
  -->
  <tiers>
    <tier id="common"   label="Common"   points="10"  minRarity="0"/>
    <tier id="uncommon" label="Uncommon" points="30"  minRarity="50"/>
    <tier id="rare"     label="Rare"     points="60"  minRarity="75"/>
    <tier id="deep"     label="Deep Cut" points="85"  minRarity="90"/>
    <tier id="elite"    label="Elite"    points="100" elite="true" minRarity="75"/>
  </tiers>

  <!--
    Where autofill gets rarity from; shares are averaged by weight.
    kind="pageviews" (any Wikimedia project) or kind="clickstream" (clicks from a
    question's <context> article; de/en/es/fa/fr/it/ja/pl/pt/ru/zh Wikipedias).
    Add manual="true" to <rarity> to set every tier by hand instead.
  -->
  <rarity months="12" curve="0.5">
    <source kind="pageviews" project="en.wikipedia" weight="1"/>
    <elite strategy="sitelinks" max="3" minSitelinks="15"/>
    <!-- enabled="true" lets real player answers move tiers; settle="midnight" re-scores everyone fairly after the day. -->
    <playerData enabled="false" priorWeight="50" minPlayers="20" settle="midnight"/>
  </rarity>

  <!-- Empty dates rerun a random mix of past questions ("none" to switch off). -->
  <schedule fallback="rerun" questions="0" cooldown="7"/>

  <!-- Page language (en, pt, es built in); override any line with <text key="play">Go!</text>. -->
  <ui lang="en"/>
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
  Then run "illion autofill" on this folder.
  Questions in <pool> have no date yet: "illion schedule" moves them onto empty dates.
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

  <pool>
  </pool>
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
