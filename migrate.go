package main

import (
	"fmt"
	"io/ioutil"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func migrateFilesToDB() error {
	log.Println("Starting migration from filesystem to database...")
	
	if c.FilesDirectory == "" {
		return fmt.Errorf("FilesDirectory not configured")
	}
	
	migrationCount := 0
	errorCount := 0
	
	// Walk through all files in the files directory
	err := filepath.Walk(c.FilesDirectory, func(filePath string, info os.FileInfo, err error) error {
		if err != nil {
			log.Printf("Error accessing path %s: %v", filePath, err)
			errorCount++
			return nil // Continue processing other files
		}
		
		// Skip directories
		if info.IsDir() {
			return nil
		}
		
		// Skip hidden files starting with dot (like .DS_Store)
		if strings.HasPrefix(info.Name(), ".") {
			return nil
		}
		
		// Get username from path
		relativePath, err := filepath.Rel(c.FilesDirectory, filePath)
		if err != nil {
			log.Printf("Error getting relative path for %s: %v", filePath, err)
			errorCount++
			return nil
		}
		
		pathParts := strings.Split(relativePath, string(filepath.Separator))
		if len(pathParts) < 2 {
			log.Printf("Skipping file with invalid path structure: %s", filePath)
			return nil
		}
		
		username := pathParts[0]
		fileName := strings.Join(pathParts[1:], "/") // Reconstruct filename with subdirectories
		
		// Get user from database
		user, err := getUserByName(username)
		if err != nil {
			log.Printf("User not found for file %s (user: %s): %v", filePath, username, err)
			errorCount++
			return nil
		}
		
		// Check if file already exists in database
		existingFile, err := getFileByName(username, fileName)
		if err == nil && existingFile != nil {
			log.Printf("File already exists in database, skipping: %s", fileName)
			return nil
		}
		
		// Read file content
		content, err := ioutil.ReadFile(filePath)
		if err != nil {
			log.Printf("Error reading file %s: %v", filePath, err)
			errorCount++
			return nil
		}
		
		// Get filesystem timestamps
		modTime := info.ModTime()
		
		// Insert file into database with preserved timestamps
		err = newFileWithTimestamps(user.ID, fileName, content, modTime, modTime)
		if err != nil {
			log.Printf("Error inserting file into database %s: %v", fileName, err)
			errorCount++
			return nil
		}
		
		migrationCount++
		if migrationCount%100 == 0 {
			log.Printf("Migrated %d files so far...", migrationCount)
		}
		
		return nil
	})
	
	if err != nil {
		return fmt.Errorf("migration failed: %v", err)
	}
	
	log.Printf("Migration completed! Successfully migrated %d files, %d errors", migrationCount, errorCount)
	return nil
}

func migrateCommand() {
	log.Printf("Starting file migration to database at %s", time.Now().Format("2006-01-02 15:04:05"))
	
	err := migrateFilesToDB()
	if err != nil {
		log.Fatal("Migration failed:", err)
	}
	
	log.Println("Migration completed successfully!")
	log.Println("You can now remove the filesystem files after verifying the migration worked correctly")
}