// gmi2html provides tools to convert gemini's hypertext format (aka "gemtext") into HTML.
package gmi2html

import (
	"bufio"
	"bytes"
	"fmt"
	"html"
	"io"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
)

type GeminiReader struct {
	reader io.Reader

	// NestedBlocks is a non-standard extension which allows blockquotes to
	// nest gemtext.
	// Specifically, this causes the formal grammer to change to:
	// quote-line = ">" gemtext-line
	// default false.
	NestedBlocks bool

	// AllowedSchemes is a list of allowed URL schemes to turn into links.
	// Default is http, https, gemini and mailto.
	AllowedSchemes []string

	// Apply this filter to all the outputted text after processing lines. By
	// default, html.EscapeString.  Does not apply to HTML attributes or text in
	// preformatted blocks.
	FilterText func(string) string

	// InlineImages causes image links (detected by file extension) to render
	// as inline img tags instead of regular links. Default false.
	InlineImages bool
}

// NewReader constructs a new Gemtext reader.
func NewReader(r io.Reader) *GeminiReader {
	return &GeminiReader{
		reader:         bufio.NewReader(r),
		AllowedSchemes: []string{"", "http", "https", "gemini", "mailto"},
		FilterText:     html.EscapeString,
	}
}

/// HTMLString reads the gemini document and returns an HTML string
func (gmi *GeminiReader) HTMLString() string {
	var b bytes.Buffer
	_ = gmi.WriteHTML(&b)
	return b.String()
}

// Convert reads from a stream of gemtext and writes to the output writer.
func (gmi *GeminiReader) WriteHTML(w io.Writer) error {
	var preformatted, list bool
	// bitflag unless gmi.NestedBlocks
	var blocklevel int
	scanner := bufio.NewScanner(gmi.reader)
	for scanner.Scan() { // add one iteration of loop for cleanup
		line := scanner.Text()

		if list && !strings.HasPrefix(line, "* ") {
			fmt.Fprintln(w, "</ul>")
			list = false
		}
		brackets := countPrefix(line, '>')
		if brackets > 1 && !gmi.NestedBlocks {
			brackets = 1
		}
		for _ = range brackets - blocklevel {
			fmt.Fprintln(w, "<blockquote>")
		}
		for _ = range blocklevel - brackets {
			fmt.Fprintln(w, "</blockquote>")
		}
		blocklevel = brackets

		if blocklevel > 0 && gmi.NestedBlocks {
			line = line[blocklevel:]
		}

		switch {
		case strings.HasPrefix(line, "```"):
			alt := line[3:]
			if preformatted && alt == "" {
				fmt.Fprintln(w, "</pre>")
			} else if alt != "" {
				fmt.Fprintf(w, "<pre title='%s'>\n", html.EscapeString(alt))
			} else {
				fmt.Fprintln(w, "<pre>")
			}
			preformatted = !preformatted
		case preformatted:
			fmt.Fprintln(w, html.EscapeString(line))
		case strings.HasPrefix(line, "* "):
			if !list {
				fmt.Fprintln(w, "<ul>")
				list = true
			}
			fmt.Fprintf(w, "<li>%s</li>\n", gmi.FilterText(line[2:]))
		case strings.HasPrefix(line, "#"):
			var hl = countPrefix(line, '#')
			if hl > 3 { // max header is 3
				hl = 3
			}
			fmt.Fprintf(w, "<h%d>%s</h%d>\n", hl, gmi.FilterText(strings.TrimSpace(line[hl:])), hl)
		case strings.HasPrefix(line, "=>"):
			line = strings.TrimSpace(strings.TrimPrefix(line, "=>"))
			fields := strings.Fields(line)
			if len(fields) == 0 {
				break
			}
			link := fields[0]
			text := fields[0]
			if len(fields) > 1 {
				text = strings.TrimSpace(strings.TrimPrefix(line, link))
			}
			u, err := url.Parse(link)
			if err != nil || !slices.Contains(gmi.AllowedSchemes, u.Scheme) {
				fmt.Fprintf(w, "<p>%s</p>\n", gmi.FilterText(line))
			} else if gmi.InlineImages && isImageURL(link) {
				fmt.Fprintf(w, "<p><img src=\"%s\" alt=\"%s\" title=\"%s\" /></p>\n", html.EscapeString(link), html.EscapeString(text), html.EscapeString(text))
			} else {
				fmt.Fprintf(w, "<p><a href=\"%s\">%s</a></p>\n", html.EscapeString(link), gmi.FilterText(text))
			}
		case line == "":
			fmt.Fprintln(w, "<br />")
		case strings.HasPrefix(line, ">"):
			fmt.Fprintf(w, "<p>%s</p>\n", gmi.FilterText(line[1:]))
		default:
			fmt.Fprintf(w, "<p>%s</p>\n", gmi.FilterText(line))
		}
		if err := scanner.Err(); err != nil {
			return err
		}
	}
	// cleanup any unclosed tags
	for _ = range blocklevel {
		fmt.Fprintln(w, "</blockquote>")
	}
	if list {
		fmt.Fprintln(w, "</ul>")
	}
	if preformatted {
		fmt.Fprintln(w, "</pre>")
	}
	return nil
}

// ConvertString converts a gemtext string to an HTML string using the default
// configuration
func ConvertString(in string) string {
	r := strings.NewReader(in)
	g := NewReader(r)
	return g.HTMLString()
}

// countPrefix counts the number of times a rune c occurs at the start of string s
func countPrefix(s string, c byte) int {
	var n int
	for n < len(s) {
		if s[n] == c {
			n += 1
		} else {
			break
		}
	}
	return n
}

// isImageURL checks if a URL points to an image based on its file extension
func isImageURL(urlStr string) bool {
	imageExts := []string{".jpg", ".jpeg", ".png", ".gif"}
	u, err := url.Parse(urlStr)
	if err != nil {
		ext := strings.ToLower(filepath.Ext(urlStr))
		return slices.Contains(imageExts, ext)
	}
	ext := strings.ToLower(filepath.Ext(u.Path))
	return slices.Contains(imageExts, ext)
}
