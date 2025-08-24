package main

import (
	"archive/zip"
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
		if strings.HasPrefix(text, "=>") && strings.Contains(text, "."+c.Host) && (strings.Contains(text, "gemini://") || strings.Contains(text, "https://")) {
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

// get the user-relative local path from the filespath
// NOTE -- dont use on unsafe input ( I think )
func getLocalPath(filesPath string) string {
	l := len(strings.Split(c.FilesDirectory, "/"))
	return strings.Join(strings.Split(filesPath, "/")[l+1:], "/")
}

func getCreator(filePath string) string {
	l := len(strings.Split(c.FilesDirectory, "/"))
	r := strings.Split(filePath, "/")[l]
	return r
}

// safe
func getUserDirectory(username string) string {
	// extra filepath.clean just to be safe
	userFolder := path.Join(c.FilesDirectory, cleanPath(username))
	return userFolder
}

func safeGetFilePath(username string, filename string) string {
	return path.Join(getUserDirectory(username), cleanPath(filename))
}

func isGemini(filename string) bool {
	extension := path.Ext(filename)
	return extension == ".gmi" || extension == ".gemini"
}

const solarYearSecs = 31556926

func timeago(t time.Time) string {
	d := time.Since(t)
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

func dirSize(path string) (int64, error) {
	var size int64
	err := filepath.Walk(path, func(_ string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if !info.IsDir() {
			size += info.Size()
		}
		return err
	})
	return size, err
}

// / Perform some checks to make sure the file is OK to upload
func checkIfValidFile(username string, filename string, fileBytes []byte) error {
	if len(filename) == 0 {
		return fmt.Errorf("Please enter a filename")
	}
	if len(filename) > 256 { // arbitrarily chosen
		return fmt.Errorf("Filename is too long")
	}
	ext := strings.ToLower(path.Ext(filename))
	found := false
	for _, mimetype := range c.OkExtensions {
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
	if len(fileBytes) > c.MaxFileBytes {
		return fmt.Errorf("File too large. File was %d bytes, Max file size is %d", len(fileBytes), c.MaxFileBytes)
	}
	myFiles, err := getMyFilesRecursive("", username)
	if err != nil {
		return err
	}
	if len(myFiles) >= c.MaxFilesPerUser {
		return fmt.Errorf("You have reached the max number of files. Delete some before uploading")
	}
	
	// Calculate current user storage from database
	user, err := getUserByName(username)
	if err != nil {
		return err
	}
	
	var currentSize int64
	rows, err := DB.Query("SELECT LENGTH(content) FROM files WHERE authorid = ?", user.ID)
	if err != nil {
		return err
	}
	defer rows.Close()
	
	for rows.Next() {
		var fileSize int64
		err = rows.Scan(&fileSize)
		if err != nil {
			return err
		}
		currentSize += fileSize
	}
	
	if currentSize+int64(len(fileBytes)) > c.MaxUserBytes {
		return fmt.Errorf("You are out of storage space. Delete some files before continuing.")
	}
	return nil
}

func zipit(source string, target io.Writer) error {
	archive := zip.NewWriter(target)

	info, err := os.Stat(source)
	if err != nil {
		return nil
	}

	var baseDir string
	if info.IsDir() {
		baseDir = filepath.Base(source)
	}

	filepath.Walk(source, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}

		header, err := zip.FileInfoHeader(info)
		if err != nil {
			return err
		}

		if baseDir != "" {
			header.Name = filepath.Join(baseDir, strings.TrimPrefix(path, source))
		}

		if info.IsDir() {
			header.Name += "/"
		} else {
			header.Method = zip.Deflate
		}

		writer, err := archive.CreateHeader(header)
		if err != nil {
			return err
		}

		if info.IsDir() {
			return nil
		}

		file, err := os.Open(path)
		if err != nil {
			return err
		}
		defer file.Close()
		_, err = io.Copy(writer, file)
		return err
	})

	archive.Close()

	return err
}

func createDatabaseZip(authorID int, target io.Writer) error {
	archive := zip.NewWriter(target)
	defer archive.Close()

	// Get all files for the user from database
	files, err := getUserFiles(authorID)
	if err != nil {
		return err
	}

	for _, file := range files {
		header := &zip.FileHeader{
			Name:     file.Name,
			Modified: file.Updated,
			Method:   zip.Deflate,
		}

		writer, err := archive.CreateHeader(header)
		if err != nil {
			return err
		}

		_, err = writer.Write(file.Content)
		if err != nil {
			return err
		}
	}

	return nil
}
