// Parses Gemfeed according to the companion spec:
// gemini://gemini.circumlunar.space/docs/companion/subscription.gmi
package main

import (
	"bufio"
	"path"
	"sort"
	"strings"
	"time"

	feeds "git.sr.ht/~aw/gorilla-feeds"
)

type Gemfeed struct {
	Title   string
	Creator string
	Url     string
	Entries []FeedEntry
}

func (gf *Gemfeed) toAtomFeed() string {
	feed := feeds.Feed{
		Title:  gf.Title,
		Author: &feeds.Author{Name: gf.Creator},
		Link:   &feeds.Link{Href: gf.Url},
	}
	feed.Items = []*feeds.Item{}
	for _, fe := range gf.Entries {
		feed.Items = append(feed.Items, &feeds.Item{
			Title:   fe.Title,
			Link:    &feeds.Link{Href: fe.Url}, // Rel=alternate?
			Created: fe.Date,                   // Updated not created?
			Content: fe.Content,
		})
	}
	res, _ := feed.ToAtom()
	return res
}

type FeedEntry struct {
	Title      string
	Url        string
	Date       time.Time
	DateString string
	Feed       *Gemfeed
	File       string // TODO refactor
	Content    string
}

// Non-standard extension
// Requires yyyy-mm-dd formatted files
func generateFeedFromUser(user User) (Gemfeed, error) {
	feed := Gemfeed{
		Title:   strings.Title(user.Username) + "'s Gemlog",
		Creator: user.Username,
		Url:     user.Username + "." + Host + "/gemlog",
	}
	files, err := getGemlogFiles(user.ID)
	if err != nil {
		return Gemfeed{}, err
	}
	for _, file := range files {
		base := path.Base(file.Path)
		if len(base) >= 10 {
			entry := FeedEntry{}
			date, err := time.Parse("2006-01-02", base[:10])
			if err != nil {
				return Gemfeed{}, err
			}
			entry.Date = date
			entry.DateString = base[:10]
			entry.Feed = &feed
			scanner := bufio.NewScanner(strings.NewReader(file.Content))
			for scanner.Scan() {
				// skip blank lines
				if scanner.Text() == "" {
					continue
				}
				line := scanner.Text()
				if strings.HasPrefix(line, "#") {
					entry.Title = strings.Trim(line, "# \t")
				} else {
					var title string
					if len(line) > 50 {
						title = line[:50]
					} else {
						title = line
					}
					entry.Title = "[" + title + "...]"
				}
				break
			}
			entry.Content = file.Content
			entry.Url = feed.Url + file.Path
			feed.Entries = append(feed.Entries, entry)
		}
	}
	// Reverse chronological sort
	sort.Slice(feed.Entries, func(i, j int) bool {
		return feed.Entries[i].Date.After(feed.Entries[j].Date)
	})
	return feed, nil
}
