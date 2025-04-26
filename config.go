package main

import (
	"path/filepath"

	"github.com/BurntSushi/toml"
)

const HiddenFolder = ".hidden"
const GemlogFolder = "gemlog"

type Config struct {
	FilesDirectory     string
	TemplatesDirectory string
	Host               string
	SecretKey          string
	DBFile             string
	AnalyticsDBFile    string
	GeminiCertStore    string
	SMTPServer         string
	SMTPUsername       string
	SMTPPassword       string
	HostKeyPath        string

	// Not From TOML
	OkExtensions    []string
	MaxFileBytes    int
	MaxFilesPerUser int
	MaxUserBytes    int64
	CookieStoreKey  string
	EnableSFTP      bool
	SiteTitle       string
	HttpPort        int
}

// TODO WIP getting away from TOML

func getConfig(filename string) (Config, error) {
	var config Config
	// Attempt to overwrite defaults from file
	_, err := toml.DecodeFile(filename, &config)
	if err != nil {
		return config, err
	}
	// Workaround for how some of my path fns are written
	config.FilesDirectory, _ = filepath.Abs(config.FilesDirectory)

	config.HttpPort = 8165
	config.SiteTitle = "flounder" // TODO just hardcode this
	config.EnableSFTP = true
	config.MaxFileBytes = 128000   // 128 KB
	config.MaxUserBytes = 10000000 // 10 MB
	config.MaxFilesPerUser = 1024
	config.OkExtensions = []string{".gmi", ".txt", ".jpg", ".gif", ".png", ".json", ".gemini", ""}

	return config, nil
}
