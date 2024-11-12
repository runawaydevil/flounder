package main

import (
	"strings"
	"time"
)

func getFile(user, path string) (string, error) {
	return "", nil
}

func saveFile(user int, path string, fileData []byte) error {
	return nil
}

func renameFile(user int, path, newPath string) error {
	return nil
}

func deleteFile(uid int, path string) error {
	return nil
}

type File struct { // also folders
	Owner       User
	Name        string // includes folder
	UpdatedTime time.Time
	IsText      bool
	Host        string
	Content     string
	Path        string
}

func getGemlogFiles(user int) ([]File, error) { // TODO cache this function
	return nil, nil
}

func getMyFiles(userID int) ([]File, error) {
	return nil, nil
}

func getChildren(userID int, folder string) ([]File, error) {
	// TODO
	return nil, nil
}

// if userID is not set, get all
// TODO skip hidden
func getRecentFiles(skipHidden bool) ([]File, error) {
	rows, err := stmtGetRecentFiles.Query()
	if err != nil {
		return nil, err
	}
	var files []File
	for rows.Next() {
		var f File
		err = rows.Scan(&f.Name) // TODO fill out
		if err != nil {
			return nil, err
		}
		if skipHidden && strings.HasPrefix(f.Name, ".hidden") {
		} else {
			files = append(files, f)
		}
	}
	return files, nil
}

func getUserRecentFiles(user string, skipHidden bool) ([]File, error) {
	return nil, nil
}
