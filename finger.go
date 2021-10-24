package main

import (
	"context"
	"io"
	"log"
	"os"
	"path"
	"path/filepath"
	"time"

	"github.com/mitchellh/go-finger"
)

func runFingerServer() {
	log.Println("Starting finger server")
	s := &finger.Server{
		Handler: finger.HandlerFunc(func(ctx context.Context, w io.Writer, q *finger.Query) {
			userName := filepath.Clean(q.Username)
			fullPath := path.Join(c.FilesDirectory, userName, "finger")
			f, err := os.Open(fullPath)
			if err != nil {
				w.Write([]byte("Not found\n"))
				return
			}
			_, err = io.Copy(w, f)
			if err != nil {
				w.Write([]byte("Error\n"))
				return
			}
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
