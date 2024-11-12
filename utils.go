package main

import (
	"bufio"
	"fmt"
	"io"
	"mime"
	"net"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"
)

func getSchemedFlounderLinkLines(r io.Reader) []string {
	scanner := bufio.NewScanner(r)
	result := []string{}
	for scanner.Scan() {
		text := scanner.Text()
		// TODO use actual parser
		if strings.HasPrefix(text, "=>") && strings.Contains(text, "."+Host) && (strings.Contains(text, "gemini://") || strings.Contains(text, "https://")) {
			result = append(result, text)
		}
	}
	return result
}

func isOkUsername(s string) error {
	if len(s) < 1 {
		return fmt.Errorf("Username is too short")
	}
	if len(s) > 32 {
		return fmt.Errorf("Username is too long. 32 char max.")
	}
	for _, char := range s {
		if !strings.Contains(ok, strings.ToLower(string(char))) {
			return fmt.Errorf("Username contains invalid characters. Valid characters include lowercase letters, numbers, and hyphens.")
		}
	}
	for _, username := range bannedUsernames {
		if username == s {
			return fmt.Errorf("Username is not allowed.")
		}
	}
	return nil
}

// Check if it is a text file, first by checking mimetype, then by reading bytes
// Stolen from https://github.com/golang/tools/blob/master/godoc/util/util.go
func isTextFile(fullPath string) bool {
	isText := strings.HasPrefix(mime.TypeByExtension(path.Ext(fullPath)), "text")
	if isText {
		return true
	}
	const max = 1024 // at least utf8.UTFMax
	s := make([]byte, 1024)
	f, err := os.Open(fullPath)
	if os.IsNotExist(err) {
		return true // for the purposes of editing, we return true
	}
	n, err := f.Read(s)
	s = s[0:n]
	if err != nil {
		return false
	}
	f.Close()

	for i, c := range string(s) {
		if i+utf8.UTFMax > len(s) {
			// last char may be incomplete - ignore
			break
		}
		if c == 0xFFFD || c < ' ' && c != '\n' && c != '\t' && c != '\f' {
			// decoding error or control character - not a text file
			return false
		}
	}
	return true
}
func isGemini(filename string) bool {
	extension := path.Ext(filename)
	return extension == ".gmi" || extension == ".gemini"
}

const solarYearSecs = 31556926

func timeago(t *time.Time) string {
	d := time.Since(*t)
	var metric string
	var amount int
	if d.Seconds() < 60 {
		amount = int(d.Seconds())
		metric = "second"
	} else if d.Minutes() < 60 {
		amount = int(d.Minutes())
		metric = "minute"
	} else if d.Hours() < 24 {
		amount = int(d.Hours())
		metric = "hour"
	} else if d.Seconds() < solarYearSecs {
		amount = int(d.Hours()) / 24
		metric = "day"
	} else {
		amount = int(d.Seconds()) / solarYearSecs
		metric = "year"
	}
	if amount == 1 {
		return fmt.Sprintf("%d %s ago", amount, metric)
	} else {
		return fmt.Sprintf("%d %ss ago", amount, metric)
	}
}
func GetIPFromRemoteAddress(remoteAddress string) string {
	ip, _, err := net.SplitHostPort(remoteAddress)
	if err == nil {
		return ip
	}
	return remoteAddress
}

// Safe
func cleanPath(thepath string) string {
	res := filepath.FromSlash(path.Clean("/" + strings.Trim(thepath, "/")))
	if strings.Contains(res, "..") { // sanity check
		return ""
	}
	return res
}

/// Perform some checks to make sure the file is OK to upload
func checkIfValidFile(username string, filename string, fileBytes []byte) error {
	if len(filename) == 0 {
		return fmt.Errorf("Please enter a filename")
	}
	if len(filename) > 256 { // arbitrarily chosen
		return fmt.Errorf("Filename is too long")
	}
	ext := strings.ToLower(path.Ext(filename))
	found := false
	for _, mimetype := range OkExtensions {
		if ext == mimetype {
			found = true
		}
	}
	if username == "alex" && ext == ".html" { // obviously a hack TODO
		found = true
	}
	if !found {
		return fmt.Errorf("Invalid file extension: %s", ext)
	}
	if len(fileBytes) > MaxFileBytes {
		return fmt.Errorf("File too large. File was %d bytes, Max file size is %d", len(fileBytes), MaxFileBytes)
	}
	return nil
}
