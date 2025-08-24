package main

import (
	"database/sql"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// BackupSchedule defines backup retention schedules
type BackupSchedule struct {
	Name     string
	Days     int
	MaxKeep  int // Maximum number of backups to keep for this schedule
}

var backupSchedules = []BackupSchedule{
	{"daily", 1, 7},      // Keep 7 daily backups
	{"weekly", 7, 8},     // Keep 8 weekly backups (2 months)
	{"monthly", 30, 12},  // Keep 12 monthly backups (1 year)
}

// startBackupJob starts the background backup job
func startBackupJob() {
	go func() {
		// Run initial backup after 1 minute
		time.Sleep(1 * time.Minute)
		
		// Create initial backups
		log.Println("Starting database backup service")
		runBackups()
		
		// Run backups every hour
		ticker := time.NewTicker(1 * time.Hour)
		defer ticker.Stop()
		
		for range ticker.C {
			runBackups()
		}
	}()
}

// runBackups checks each schedule and creates backups as needed
func runBackups() {
	if c.DBFile == "" {
		log.Println("No database file configured, skipping backup")
		return
	}
	
	dbPath := c.DBFile
	dbDir := filepath.Dir(dbPath)
	dbName := strings.TrimSuffix(filepath.Base(dbPath), filepath.Ext(dbPath))
	
	now := time.Now()
	
	for _, schedule := range backupSchedules {
		// Check if we need a backup for this schedule
		if shouldCreateBackup(dbDir, dbName, schedule, now) {
			backupPath := generateBackupPath(dbDir, dbName, schedule.Name, now)
			if createBackup(dbPath, backupPath) {
				log.Printf("Created %s backup: %s", schedule.Name, filepath.Base(backupPath))
				
				// Clean up old backups for this schedule
				cleanupOldBackups(dbDir, dbName, schedule)
			}
		}
	}
}

// shouldCreateBackup determines if a backup is needed for the given schedule
func shouldCreateBackup(dbDir, dbName string, schedule BackupSchedule, now time.Time) bool {
	// Find the most recent backup for this schedule
	pattern := fmt.Sprintf("%s_backup_%s_*.db", dbName, schedule.Name)
	matches, err := filepath.Glob(filepath.Join(dbDir, pattern))
	if err != nil {
		log.Printf("Error checking existing backups: %v", err)
		return true // Create backup if we can't check
	}
	
	if len(matches) == 0 {
		return true // No backups exist, create one
	}
	
	// Find the most recent backup
	var mostRecent time.Time
	for _, match := range matches {
		if t := extractTimeFromBackupPath(match); !t.IsZero() {
			if t.After(mostRecent) {
				mostRecent = t
			}
		}
	}
	
	// Check if enough time has passed
	daysSince := int(now.Sub(mostRecent).Hours() / 24)
	return daysSince >= schedule.Days
}

// generateBackupPath creates a backup file path with timestamp
func generateBackupPath(dbDir, dbName, scheduleType string, t time.Time) string {
	timestamp := t.Format("20060102_150405")
	filename := fmt.Sprintf("%s_backup_%s_%s.db", dbName, scheduleType, timestamp)
	return filepath.Join(dbDir, filename)
}

// createBackup creates a backup of the database using SQLite's backup API
func createBackup(srcPath, dstPath string) bool {
	// Open source database
	srcDB, err := sql.Open("sqlite3", srcPath)
	if err != nil {
		log.Printf("Error opening source database for backup: %v", err)
		return false
	}
	defer srcDB.Close()
	
	// Create destination database
	dstDB, err := sql.Open("sqlite3", dstPath)
	if err != nil {
		log.Printf("Error creating backup database: %v", err)
		return false
	}
	defer dstDB.Close()
	
	// Use SQLite's backup functionality via VACUUM INTO
	query := fmt.Sprintf("VACUUM INTO '%s'", dstPath)
	_, err = srcDB.Exec(query)
	if err != nil {
		log.Printf("Error creating backup: %v", err)
		// Clean up failed backup file
		os.Remove(dstPath)
		return false
	}
	
	return true
}

// extractTimeFromBackupPath extracts timestamp from backup filename
func extractTimeFromBackupPath(path string) time.Time {
	base := filepath.Base(path)
	// Expected format: dbname_backup_schedule_20060102_150405.db
	parts := strings.Split(base, "_")
	if len(parts) < 4 {
		return time.Time{}
	}
	
	// Find the timestamp parts (last two parts before .db)
	for i := len(parts) - 2; i > 0; i-- {
		if len(parts[i]) == 8 && len(parts[i+1]) >= 6 {
			// Try to parse date and time
			dateStr := parts[i]
			timeStr := strings.TrimSuffix(parts[i+1], ".db")
			timestampStr := dateStr + "_" + timeStr
			
			if t, err := time.Parse("20060102_150405", timestampStr); err == nil {
				return t
			}
		}
	}
	
	return time.Time{}
}

// cleanupOldBackups removes old backups beyond the retention limit
func cleanupOldBackups(dbDir, dbName string, schedule BackupSchedule) {
	pattern := fmt.Sprintf("%s_backup_%s_*.db", dbName, schedule.Name)
	matches, err := filepath.Glob(filepath.Join(dbDir, pattern))
	if err != nil {
		log.Printf("Error finding backups for cleanup: %v", err)
		return
	}
	
	if len(matches) <= schedule.MaxKeep {
		return // Nothing to clean up
	}
	
	// Sort backups by timestamp (newest first)
	type backupInfo struct {
		path string
		time time.Time
	}
	
	var backups []backupInfo
	for _, match := range matches {
		if t := extractTimeFromBackupPath(match); !t.IsZero() {
			backups = append(backups, backupInfo{match, t})
		}
	}
	
	// Sort by time descending (newest first)
	for i := 0; i < len(backups)-1; i++ {
		for j := i + 1; j < len(backups); j++ {
			if backups[i].time.Before(backups[j].time) {
				backups[i], backups[j] = backups[j], backups[i]
			}
		}
	}
	
	// Remove old backups beyond MaxKeep
	for i := schedule.MaxKeep; i < len(backups); i++ {
		if err := os.Remove(backups[i].path); err != nil {
			log.Printf("Error removing old backup %s: %v", backups[i].path, err)
		} else {
			log.Printf("Cleaned up old %s backup: %s", schedule.Name, filepath.Base(backups[i].path))
		}
	}
}

// listBackups shows current backups (utility function for debugging)
func listBackups() {
	if c.DBFile == "" {
		return
	}
	
	dbDir := filepath.Dir(c.DBFile)
	dbName := strings.TrimSuffix(filepath.Base(c.DBFile), filepath.Ext(c.DBFile))
	
	pattern := fmt.Sprintf("%s_backup_*.db", dbName)
	matches, err := filepath.Glob(filepath.Join(dbDir, pattern))
	if err != nil {
		log.Printf("Error listing backups: %v", err)
		return
	}
	
	log.Printf("Found %d database backups:", len(matches))
	for _, match := range matches {
		info, err := os.Stat(match)
		if err != nil {
			continue
		}
		log.Printf("  %s (size: %d bytes, modified: %s)", 
			filepath.Base(match), info.Size(), info.ModTime().Format("2006-01-02 15:04:05"))
	}
}
