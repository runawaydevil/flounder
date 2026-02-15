// Parses Gemfeed according to the companion spec:
// gemini://gemini.circumlunar.space/docs/companion/subscription.gmi
package main

import (
	"bufio"
	"net/url"
	"path"
	"sort"
	"strings"
	"time"

	feeds "git.sr.ht/~aw/gorilla-feeds"
)

type Gemfeed struct {
	Title   string
	Creator string
	Url     *url.URL
	Entries []FeedEntry
}

func (gf *Gemfeed) toAtomFeed() string {
	feed := feeds.Feed{
		Title:  gf.Title,
		Author: &feeds.Author{Name: gf.Creator},
		Link:   &feeds.Link{Href: gf.Url.String()},
	}
	feed.Items = []*feeds.Item{}
	for _, fe := range gf.Entries {
		feed.Items = append(feed.Items, &feeds.Item{
			Title:   fe.Title,
			Link:    &feeds.Link{Href: fe.Url.String()}, // Rel=alternate?
			Created: fe.Date,                            // Updated not created?
			Content: fe.Content,
		})
	}
	feed.Updated = latestFeedTime(feed.Items)
	res, _ := feed.ToAtom()
	return res
}

type FeedEntry struct {
	Title      string
	Url        *url.URL
	Date       time.Time
	DateString string
	Feed       *Gemfeed
	File       string // TODO refactor
	Content    string
}

// urlFromFile creates URL from database file info
func urlFromFile(creator, fileName string) url.URL {
	baseUrl := url.URL{}
	baseUrl.Host = creator + "." + c.Host
	baseUrl.Path = "/" + fileName
	return baseUrl
}

// Non-standard extension
// Requires yyyy-mm-dd formatted files
func generateFeedFromUser(user string) *Gemfeed {
	// Create base URL for gemlog
	baseUrl := url.URL{}
	baseUrl.Host = user + "." + c.Host
	baseUrl.Path = "/" + GemlogFolder

	feed := Gemfeed{
		Title:   strings.Title(user) + "'s Gemlog",
		Creator: user,
		Url:     &baseUrl,
	}

	// Get user from database
	userObj, err := getUserByName(user)
	if err != nil {
		return nil
	}

	// Get all files in gemlog directory from database
	gemlogPrefix := GemlogFolder + "/"
	rows, err := DB.Query("SELECT name, content, updated FROM files WHERE authorid = ? AND (name LIKE ? OR name = ?) ORDER BY name",
		userObj.ID, gemlogPrefix+"%", GemlogFolder)
	if err != nil {
		return nil
	}
	defer rows.Close()

	for rows.Next() {
		var fileName string
		var content []byte
		var updated time.Time

		err = rows.Scan(&fileName, &content, &updated)
		if err != nil {
			continue
		}

		// Skip the gemlog folder itself
		if fileName == GemlogFolder {
			continue
		}

		// Extract just the filename part
		base := path.Base(fileName)
		if len(base) >= 10 {
			entry := FeedEntry{}
			date, err := time.Parse("2006-01-02", base[:10])
			if err != nil {
				continue
			}
			entry.Date = date
			entry.DateString = base[:10]
			entry.Feed = &feed

			// Parse content for title
			scanner := bufio.NewScanner(strings.NewReader(string(content)))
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

			entry.Content = string(content)
			entry.File = fileName
			u := urlFromFile(user, fileName)
			entry.Url = &u
			feed.Entries = append(feed.Entries, entry)
		}
	}

	// Reverse chronological sort
	sort.Slice(feed.Entries, func(i, j int) bool {
		return feed.Entries[i].Date.After(feed.Entries[j].Date)
	})
	return &feed
}

// latestFeedTime returns the most recent date from a list of feed items,
// or zero time if the list is empty.
func latestFeedTime(items []*feeds.Item) time.Time {
	var latest time.Time
	for _, item := range items {
		if item.Created.After(latest) {
			latest = item.Created
		}
	}
	return latest
}
