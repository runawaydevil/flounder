package main

import (
	"context"
	"io"
	"log"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/mitchellh/go-finger"
)

func runFingerServer() {
	log.Println("Starting finger server")
	s := &finger.Server{
		Handler: finger.HandlerFunc(func(ctx context.Context, w io.Writer, q *finger.Query) {
			log.Printf("finger request: %v", q)
			if q.Username == "" {
				users, err := getActiveUserNames()
				if err != nil {
					w.Write([]byte("Error\n"))
				}
				w.Write([]byte(strings.Join(users, "\n")))
				return
			}
			userName := filepath.Clean(q.Username)
			fullPath := path.Join(c.FilesDirectory, userName, ".plan")
			f, err := os.Open(fullPath)
			if err != nil {
				w.Write([]byte("This user has not set up their finger. Check them out on gemini or the web though on flounder.online.\n"))
				return
			}
			// i, err := os.Stat(fullPath)
			if err != nil {
				w.Write([]byte("Error\n"))
				return
			}
			_, err = io.Copy(w, f)
			if err != nil {
				w.Write([]byte("Error\n"))
				return
			}
			// updatedString := i.ModTime().Format("2006-01")
			// w.Write([]byte("\n---\nUpdated: "))
			// w.Write([]byte(updatedString))
		}),
		Addr:          ":7979",
		ReadTimeout:   5 * time.Minute,
		WriteTimeout:  5 * time.Minute,
		MaxQueryBytes: 4096,
	}

	err := s.ListenAndServe()
	if err != nil {
		panic(err)
	}
}
