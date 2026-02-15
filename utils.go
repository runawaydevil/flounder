package main

import (
	"archive/zip"
	"bufio"
	"fmt"
	"io"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"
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

// Safe
func cleanPath(thepath string) string {
	res := filepath.FromSlash(path.Clean("/" + strings.Trim(thepath, "/")))
	if strings.Contains(res, "..") { // sanity check
		return ""
	}
	return res
}

// / Perform some checks to make sure the file is OK to upload
func checkIfValidFile(username string, filename string, fileBytes []byte) error {
	if len(filename) == 0 {
		return fmt.Errorf("Please enter a filename")
	}
	if len(filename) > 256 { // arbitrarily chosen
		return fmt.Errorf("Filename is too long")
	}
	if strings.ContainsRune(filename, 0) {
		return fmt.Errorf("Filename contains invalid characters")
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

	// Check if this is a new file or updating existing file
	existingFile, _ := getFileByName(username, filename)
	isNewFile := existingFile == nil

	// Only check max files limit for new files
	if isNewFile && len(myFiles) >= c.MaxFilesPerUser {
		return fmt.Errorf("You have reached the max number of files. Delete some before uploading")
	}

	// Calculate current user storage from database
	user, err := getUserByName(username)
	if err != nil {
		return err
	}

	var currentSize int64
	rows, err := DB.Query("SELECT COALESCE(LENGTH(content), 0) FROM files WHERE authorid = ?", user.ID)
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

	// If updating an existing file, subtract its current size from the total
	// since it will be replaced
	var existingFileSize int64
	if existingFile != nil {
		existingFileSize = int64(len(existingFile.Content))
	}

	newTotalSize := currentSize - existingFileSize + int64(len(fileBytes))
	if newTotalSize > c.MaxUserBytes {
		return fmt.Errorf("You are out of storage space. Delete some files before continuing.")
	}
	return nil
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

func buildFileTree(files []File) []File {
	// Create a map to track directory nodes
	dirMap := make(map[string]*File)
	var result []File
	
	// First pass: create all directories
	for _, file := range files {
		pathParts := strings.Split(file.Name, "/")
		if len(pathParts) > 1 {
			// This file is in a subdirectory
			for i := 1; i <= len(pathParts)-1; i++ {
				dirPath := strings.Join(pathParts[:i], "/")
				if _, exists := dirMap[dirPath]; !exists {
					dirFile := File{
						Creator:     file.Creator,
						Name:        dirPath,
						UpdatedTime: file.UpdatedTime,
						TimeAgo:     file.TimeAgo,
						IsText:      false,
						Children:    []File{},
						Host:        file.Host,
					}
					dirMap[dirPath] = &dirFile
				}
			}
		}
	}
	
	// Second pass: place files in their correct directories
	for _, file := range files {
		pathParts := strings.Split(file.Name, "/")
		if len(pathParts) == 1 {
			// Root level file
			result = append(result, file)
		} else {
			// File in subdirectory
			parentPath := strings.Join(pathParts[:len(pathParts)-1], "/")
			if parentDir, exists := dirMap[parentPath]; exists {
				parentDir.Children = append(parentDir.Children, file)
			}
		}
	}
	
	// Third pass: add directories to their parent directories or root
	for _, dir := range dirMap {
		pathParts := strings.Split(dir.Name, "/")
		if len(pathParts) == 1 {
			// Root level directory
			result = append(result, *dir)
		} else {
			// Subdirectory
			parentPath := strings.Join(pathParts[:len(pathParts)-1], "/")
			if parentDir, exists := dirMap[parentPath]; exists {
				parentDir.Children = append(parentDir.Children, *dir)
			}
		}
	}
	
	// Fourth pass: sort all children recursively
	sortFiles(&result)
	for _, dir := range dirMap {
		sortFiles(&dir.Children)
	}
	
	return result
}

func sortFiles(files *[]File) {
	sort.Slice(*files, func(i, j int) bool {
		// Folders come before files
		iIsFolder := len((*files)[i].Children) > 0
		jIsFolder := len((*files)[j].Children) > 0
		
		if iIsFolder && !jIsFolder {
			return true // i is folder, j is file -> i comes first
		}
		if !iIsFolder && jIsFolder {
			return false // i is file, j is folder -> j comes first
		}
		
		// Both are folders or both are files, sort alphabetically by name
		iName := (*files)[i].Name
		jName := (*files)[j].Name
		
		// Extract just the last part of the path for comparison
		iParts := strings.Split(iName, "/")
		jParts := strings.Split(jName, "/")
		iBaseName := iParts[len(iParts)-1]
		jBaseName := jParts[len(jParts)-1]
		
		return strings.ToLower(iBaseName) < strings.ToLower(jBaseName)
	})
}
