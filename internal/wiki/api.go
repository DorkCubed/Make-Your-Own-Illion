package wiki

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"sort"
	"strings"
	"time"
)

// Page is what a wiki knows about one title.
type Page struct {
	Title          string   // canonical title after redirects
	Missing        bool     // no such article
	Disambiguation bool     // the title is a disambiguation page
	WikidataID     string   // e.g. "Q615"
	Redirects      []string // titles that redirect here - free aliases
}

// SiteID turns a project ("pt.wikipedia") into its Wikidata site id ("ptwiki").
func SiteID(project string) string {
	lang, kind, _ := strings.Cut(project, ".")
	lang = strings.ReplaceAll(lang, "-", "_")
	if kind == "wikipedia" {
		return lang + "wiki"
	}
	return lang + kind
}

func actionAPI(project string) string { return "https://" + project + ".org/w/api.php" }

// Resolve looks titles up on a project, following redirects. The result is
// keyed by the title that was asked for.
func (c *Client) Resolve(ctx context.Context, project string, titles []string) (map[string]Page, error) {
	out := map[string]Page{}
	for start := 0; start < len(titles); start += 50 {
		batch := titles[start:min(start+50, len(titles))]
		if err := c.resolveBatch(ctx, project, batch, out); err != nil {
			return nil, err
		}
	}
	return out, nil
}

type queryResponse struct {
	Continue map[string]string `json:"continue"`
	Query    struct {
		Normalized []struct{ From, To string } `json:"normalized"`
		Redirects  []struct{ From, To string } `json:"redirects"`
		Pages      []struct {
			Title     string            `json:"title"`
			Missing   bool              `json:"missing"`
			Invalid   bool              `json:"invalid"`
			PageProps map[string]string `json:"pageprops"`
			Redirects []struct {
				Title string `json:"title"`
			} `json:"redirects"`
		} `json:"pages"`
		CategoryMembers []struct {
			Title string `json:"title"`
		} `json:"categorymembers"`
	} `json:"query"`
}

func (c *Client) resolveBatch(ctx context.Context, project string, titles []string, out map[string]Page) error {
	pages := map[string]*Page{}
	normalized := map[string]string{}
	redirected := map[string]string{}
	cont := map[string]string{}
	for {
		q := url.Values{
			"action":        {"query"},
			"format":        {"json"},
			"formatversion": {"2"},
			"redirects":     {"1"},
			"prop":          {"redirects|pageprops"},
			"ppprop":        {"disambiguation|wikibase_item"},
			"rdprop":        {"title"},
			"rdnamespace":   {"0"},
			"rdlimit":       {"max"},
			"titles":        {strings.Join(titles, "|")},
		}
		for k, v := range cont {
			q.Set(k, v)
		}
		var resp queryResponse
		if err := c.getJSON(ctx, actionAPI(project)+"?"+q.Encode(), &resp); err != nil {
			return err
		}
		for _, n := range resp.Query.Normalized {
			normalized[n.From] = n.To
		}
		for _, r := range resp.Query.Redirects {
			redirected[r.From] = r.To
		}
		for _, p := range resp.Query.Pages {
			pg, ok := pages[p.Title]
			if !ok {
				pg = &Page{Title: p.Title}
				pages[p.Title] = pg
			}
			pg.Missing = pg.Missing || p.Missing || p.Invalid
			if p.PageProps != nil {
				if id, ok := p.PageProps["wikibase_item"]; ok {
					pg.WikidataID = id
				}
				if _, ok := p.PageProps["disambiguation"]; ok {
					pg.Disambiguation = true
				}
			}
			for _, r := range p.Redirects {
				pg.Redirects = append(pg.Redirects, r.Title)
			}
		}
		if len(resp.Continue) == 0 {
			break
		}
		cont = resp.Continue
	}
	for _, t := range titles {
		final := t
		if n, ok := normalized[final]; ok {
			final = n
		}
		for i := 0; i < 5; i++ { // follow (short) redirect chains
			r, ok := redirected[final]
			if !ok {
				break
			}
			final = r
		}
		if pg, ok := pages[final]; ok {
			out[t] = *pg
		} else {
			out[t] = Page{Title: final, Missing: true}
		}
	}
	return nil
}

// MedianMonthlyViews is the median of the last `months` complete months of
// pageviews by humans (agent=user), across all platforms. The median shrugs
// off one-off spikes (a transfer saga, a viral clip) better than a sum.
// Months with no data count as zero.
func (c *Client) MedianMonthlyViews(ctx context.Context, project, title string, months int, now time.Time) (int64, error) {
	firstOfMonth := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
	end := firstOfMonth.AddDate(0, 0, -1)
	start := firstOfMonth.AddDate(0, -months, 0)
	u := fmt.Sprintf("https://wikimedia.org/api/rest_v1/metrics/pageviews/per-article/%s/all-access/user/%s/monthly/%s/%s",
		project, url.PathEscape(strings.ReplaceAll(title, " ", "_")),
		start.Format("20060102"), end.Format("20060102"))
	var resp struct {
		Items []struct {
			Views int64 `json:"views"`
		} `json:"items"`
	}
	err := c.getJSON(ctx, u, &resp)
	if errors.Is(err, ErrNotFound) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	views := make([]int64, months)
	for i, it := range resp.Items {
		if i < months {
			views[i] = it.Views
		}
	}
	sort.Slice(views, func(i, j int) bool { return views[i] < views[j] })
	mid := len(views) / 2
	if len(views)%2 == 1 {
		return views[mid], nil
	}
	return (views[mid-1] + views[mid]) / 2, nil
}

// Sitelinks is what Wikidata knows about an item's articles.
type Sitelinks struct {
	Count  int               // number of language editions of Wikipedia
	Titles map[string]string // site id ("ptwiki") -> article title
}

// Sitelinks looks Wikidata items up: how many Wikipedias cover each one (a
// cheap measure of worldwide notability) and its title on every wiki, which
// is how answers are found on projects other than the primary one.
func (c *Client) Sitelinks(ctx context.Context, ids []string) (map[string]Sitelinks, error) {
	out := map[string]Sitelinks{}
	for start := 0; start < len(ids); start += 50 {
		batch := ids[start:min(start+50, len(ids))]
		q := url.Values{
			"action": {"wbgetentities"},
			"format": {"json"},
			"props":  {"sitelinks"},
			"ids":    {strings.Join(batch, "|")},
		}
		var resp struct {
			Entities map[string]struct {
				Sitelinks map[string]struct {
					Title string `json:"title"`
				} `json:"sitelinks"`
			} `json:"entities"`
		}
		if err := c.getJSON(ctx, "https://www.wikidata.org/w/api.php?"+q.Encode(), &resp); err != nil {
			return nil, err
		}
		for id, e := range resp.Entities {
			sl := Sitelinks{Titles: map[string]string{}}
			for site, link := range e.Sitelinks {
				sl.Titles[site] = link.Title
				if isLanguageWikipedia(site) {
					sl.Count++
				}
			}
			out[id] = sl
		}
	}
	return out, nil
}

func isLanguageWikipedia(site string) bool {
	if !strings.HasSuffix(site, "wiki") {
		return false
	}
	switch site {
	case "commonswiki", "specieswiki", "metawiki", "mediawikiwiki", "wikidatawiki",
		"sourceswiki", "outreachwiki", "wikimaniawiki", "incubatorwiki", "wikifunctionswiki":
		return false
	}
	return true
}

// CategoryMembers lists the articles in a category.
func (c *Client) CategoryMembers(ctx context.Context, project, category string) ([]string, error) {
	if !strings.HasPrefix(category, "Category:") {
		category = "Category:" + category
	}
	var out []string
	cont := map[string]string{}
	for {
		q := url.Values{
			"action":        {"query"},
			"format":        {"json"},
			"formatversion": {"2"},
			"list":          {"categorymembers"},
			"cmtitle":       {category},
			"cmnamespace":   {"0"},
			"cmtype":        {"page"},
			"cmlimit":       {"max"},
		}
		for k, v := range cont {
			q.Set(k, v)
		}
		var resp queryResponse
		if err := c.getJSON(ctx, actionAPI(project)+"?"+q.Encode(), &resp); err != nil {
			return nil, err
		}
		for _, m := range resp.Query.CategoryMembers {
			out = append(out, m.Title)
		}
		if len(resp.Continue) == 0 {
			return out, nil
		}
		cont = resp.Continue
	}
}
