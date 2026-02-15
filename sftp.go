// SFTP server for users with Flounder accounts
//
//	A lot of this is copied from SFTPGo, but simplified for our use case.
package main

import (
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"path"
	"runtime/debug"
	"strings"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

type Connection struct {
	User string
}

// sftpPath strips the leading / from cleanPath since DB stores paths without it.
func sftpPath(p string) string {
	return strings.TrimPrefix(cleanPath(p), "/")
}

// escapeLike escapes SQL LIKE wildcards so user input is matched literally.
func escapeLike(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `%`, `\%`)
	s = strings.ReplaceAll(s, `_`, `\_`)
	return s
}

func (con *Connection) Fileread(request *sftp.Request) (io.ReaderAt, error) {
	// Get file from database
	fileName := sftpPath(request.Filepath)
	file, err := getFileByName(con.User, fileName)
	if err != nil {
		return nil, err
	}

	// Return a bytes reader that implements ReaderAt
	return &bytesReaderAt{data: file.Content}, nil
}

func (conn *Connection) Filewrite(request *sftp.Request) (io.WriterAt, error) {
	// check user perms -- cant write others files
	fileName := sftpPath(request.Filepath)
	err := checkIfValidFile(conn.User, fileName, []byte{})
	if err != nil {
		return nil, err
	}

	// Return a database writer that implements WriterAt and Closer
	return &dbWriterAt{
		username: conn.User,
		fileName: fileName,
		data:     make([]byte, 0),
	}, nil
}

func (conn *Connection) Filelist(request *sftp.Request) (sftp.ListerAt, error) {
	p := sftpPath(request.Filepath)
	switch request.Method {
	case "List":
		user, err := getUserByName(conn.User)
		if err != nil {
			return nil, err
		}

		// Query file names and sizes without loading content blobs
		rows, err := DB.Query("SELECT name, COALESCE(LENGTH(content),0), updated FROM files WHERE authorid = ? ORDER BY name", user.ID)
		if err != nil {
			return nil, err
		}
		defer rows.Close()

		prefix := p
		if prefix != "" {
			prefix += "/"
		}

		var fileInfos []os.FileInfo
		seenDirs := make(map[string]bool)

		for rows.Next() {
			var name string
			var size int64
			var updated time.Time
			if err := rows.Scan(&name, &size, &updated); err != nil {
				return nil, err
			}

			// Filter to files under this directory
			if prefix != "" {
				if !strings.HasPrefix(name, prefix) {
					continue
				}
				name = strings.TrimPrefix(name, prefix)
			}

			// Check if this is a direct child or in a subdirectory
			if idx := strings.Index(name, "/"); idx >= 0 {
				dirName := name[:idx]
				if !seenDirs[dirName] {
					seenDirs[dirName] = true
					fileInfos = append(fileInfos, &dbFileInfo{
						name:    dirName,
						isDir:   true,
						modTime: updated,
					})
				}
			} else {
				fileInfos = append(fileInfos, &dbFileInfo{
					name:    name,
					size:    size,
					modTime: updated,
				})
			}
		}
		return listerat(fileInfos), nil

	case "Stat":
		// Root directory
		if p == "" {
			return listerat([]os.FileInfo{&dbFileInfo{
				name:    "/",
				isDir:   true,
				modTime: time.Now(),
			}}), nil
		}

		// Check if it's a file
		file, err := getFileByName(conn.User, p)
		if err == nil {
			return listerat([]os.FileInfo{&dbFileInfo{
				name:    path.Base(file.Name),
				size:    int64(len(file.Content)),
				modTime: file.Updated,
			}}), nil
		}

		// Check if it's a directory prefix
		user, err := getUserByName(conn.User)
		if err != nil {
			return nil, err
		}
		var count int
		err = DB.QueryRow("SELECT COUNT(*) FROM files WHERE authorid = ? AND name LIKE ? ESCAPE '\\'", user.ID, escapeLike(p)+"/%").Scan(&count)
		if err != nil {
			return nil, err
		}
		if count > 0 {
			return listerat([]os.FileInfo{&dbFileInfo{
				name:    path.Base(p),
				isDir:   true,
				modTime: time.Now(),
			}}), nil
		}

		return nil, os.ErrNotExist
	}
	return nil, fmt.Errorf("Invalid command")
}

func (conn *Connection) Filecmd(request *sftp.Request) error {
	filePath := sftpPath(request.Filepath)
	targetPath := sftpPath(request.Target)

	switch request.Method {
	case "Remove":
		file, err := getFileByName(conn.User, filePath)
		if err != nil {
			return err
		}
		return deleteFile(file.ID)
	case "Mkdir":
		return nil
	case "Rmdir":
		user, err := getUserByName(conn.User)
		if err != nil {
			return err
		}
		_, err = DB.Exec("DELETE FROM files WHERE authorid = ? AND name LIKE ? ESCAPE '\\'", user.ID, escapeLike(filePath)+"/%")
		return err
	case "Rename":
		err := checkIfValidFile(conn.User, targetPath, []byte{})
		if err != nil {
			return err
		}
		file, err := getFileByName(conn.User, filePath)
		if err != nil {
			return err
		}
		return updateFile(file.ID, targetPath, file.Content)
	case "Setstat":
		return nil
	}
	return fmt.Errorf("Unsupported operation: %s", request.Method)
}

// TODO hide hidden folders
// Users have write persm on their files, read perms on all

func buildHandlers(connection *Connection) sftp.Handlers {
	return sftp.Handlers{
		connection,
		connection,
		connection,
		connection,
	}
}

// Based on example server code from golang.org/x/crypto/ssh and server_standalone
func runSFTPServer() {
	if !c.EnableSFTP {
		return
	}
	// An SSH server is represented by a ServerConfig, which holds
	// certificate details and handles authentication of ServerConns.
	config := &ssh.ServerConfig{
		PasswordCallback: func(c ssh.ConnMetadata, pass []byte) (*ssh.Permissions, error) {
			// Should use constant-time compare (or better, salt+hash) in
			// a production setting.
			if isOkUsername(c.User()) != nil { // extra check, probably unnecessary
				return nil, fmt.Errorf("Invalid username")
			}
			_, err := checkLogin(c.User(), string(pass))
			// TODO maybe give admin extra permissions?
			if err != nil {
				return nil, fmt.Errorf("password rejected for %q", c.User())
			} else {
				log.Printf("Login: %s\n", c.User())
				return nil, nil
			}
		},
	}

	privateBytes, err := loadOrGenerateHostKey()
	if err != nil {
		log.Fatal(err)
	}

	private, err := ssh.ParsePrivateKey(privateBytes)
	if err != nil {
		log.Fatal("Failed to parse private key", err)
	}

	config.AddHostKey(private)

	listener, err := net.Listen("tcp", "0.0.0.0:2024")
	if err != nil {
		log.Fatal("failed to listen for connection", err)
	}

	log.Printf("SFTP server listening on %v\n", listener.Addr())

	for {
		conn, err := listener.Accept()
		if err != nil {
			log.Fatal(err)
		}
		go acceptInboundConnection(conn, config)
	}
}

func acceptInboundConnection(conn net.Conn, config *ssh.ServerConfig) {
	defer func() {
		if r := recover(); r != nil {
			log.Printf("panic in AcceptInboundConnection: %#v stack strace: %v", r, string(debug.Stack()))
		}
	}()
	ipAddr, _, _ := net.SplitHostPort(conn.RemoteAddr().String())
	if ipAddr == "" {
		ipAddr = conn.RemoteAddr().String()
	}
	log.Println("Request from IP " + ipAddr)
	limiter := getVisitor(ipAddr)
	if limiter.Allow() == false {
		conn.Close()
		return
	}
	// Before beginning a handshake must be performed on the incoming net.Conn
	// we'll set a Deadline for handshake to complete, the default is 2 minutes as OpenSSH
	conn.SetDeadline(time.Now().Add(2 * time.Minute))

	// Before use, a handshake must be performed on the incoming net.Conn.
	sconn, chans, reqs, err := ssh.NewServerConn(conn, config)
	if err != nil {
		log.Printf("failed to accept an incoming connection: %v", err)
		return
	}
	log.Println("login detected:", sconn.User())
	fmt.Fprintf(os.Stderr, "SSH server established\n")
	// handshake completed so remove the deadline, we'll use IdleTimeout configuration from now on
	conn.SetDeadline(time.Time{})

	defer conn.Close()

	// The incoming Request channel must be serviced.
	go ssh.DiscardRequests(reqs)

	// Service the incoming Channel channel.
	channelCounter := int64(0)
	for newChannel := range chans {
		// Channels have a type, depending on the application level
		// protocol intended. In the case of an SFTP session, this is "subsystem"
		// with a payload string of "<length=4>sftp"
		fmt.Fprintf(os.Stderr, "Incoming channel: %s\n", newChannel.ChannelType())
		if newChannel.ChannelType() != "session" {
			newChannel.Reject(ssh.UnknownChannelType, "unknown channel type")
			fmt.Fprintf(os.Stderr, "Unknown channel type: %s\n", newChannel.ChannelType())
			continue
		}
		channel, requests, err := newChannel.Accept()
		if err != nil {
			log.Println("could not accept channel.", err)
			continue
		}

		channelCounter++
		fmt.Fprintf(os.Stderr, "Channel accepted\n")

		// Sessions have out-of-band requests such as "shell",
		// "pty-req" and "env".  Here we handle only the
		// "subsystem" request.
		go func(in <-chan *ssh.Request) {
			for req := range in {
				fmt.Fprintf(os.Stderr, "Request: %v\n", req.Type)
				ok := false
				switch req.Type {
				case "subsystem":
					fmt.Fprintf(os.Stderr, "Subsystem: %s\n", req.Payload[4:])
					if string(req.Payload[4:]) == "sftp" {
						ok = true
					}
				}
				fmt.Fprintf(os.Stderr, " - accepted: %v\n", ok)
				req.Reply(ok, nil)
			}
		}(requests)
		connection := Connection{sconn.User()}
		root := buildHandlers(&connection)
		server := sftp.NewRequestServer(channel, root)
		if err := server.Serve(); err == io.EOF {
			server.Close()
			log.Println("sftp client exited session.")
		} else if err != nil {
			log.Println("sftp server completed with error:", err)
			return
		}
	}
}

// loadOrGenerateHostKey loads the SSH host key from the database,
// generating a new one if none exists.
func loadOrGenerateHostKey() ([]byte, error) {
	privPEM, err := getConfigValue("ssh_host_key")
	if err == nil {
		return []byte(privPEM), nil
	}

	log.Println("Host key not found in database, generating new key")

	key, err := rsa.GenerateKey(rand.Reader, 4096)
	if err != nil {
		return nil, err
	}

	var buf bytes.Buffer
	priv := &pem.Block{
		Type:  "RSA PRIVATE KEY",
		Bytes: x509.MarshalPKCS1PrivateKey(key),
	}
	if err := pem.Encode(&buf, priv); err != nil {
		return nil, err
	}

	pemBytes := buf.Bytes()
	if err := setConfigValue("ssh_host_key", string(pemBytes)); err != nil {
		return nil, err
	}

	return pemBytes, nil
}

// Database-backed implementations for SFTP

// bytesReaderAt implements ReaderAt for byte slices
type bytesReaderAt struct {
	data []byte
}

func (b *bytesReaderAt) ReadAt(p []byte, off int64) (n int, err error) {
	if off < 0 {
		return 0, fmt.Errorf("negative offset")
	}
	if off >= int64(len(b.data)) {
		return 0, io.EOF
	}
	n = copy(p, b.data[off:])
	if n < len(p) {
		err = io.EOF
	}
	return
}

// dbWriterAt implements WriterAt for database files
type dbWriterAt struct {
	username string
	fileName string
	data     []byte
	written  bool
}

func (w *dbWriterAt) WriteAt(p []byte, off int64) (n int, err error) {
	if off < 0 {
		return 0, fmt.Errorf("negative offset")
	}

	// Reject writes that would exceed the max file size to prevent OOM
	end := off + int64(len(p))
	if end > int64(c.MaxFileBytes) {
		return 0, fmt.Errorf("file too large")
	}

	// Expand data slice if necessary
	if end > int64(len(w.data)) {
		newData := make([]byte, end)
		copy(newData, w.data)
		w.data = newData
	}

	n = copy(w.data[off:], p)
	w.written = true
	return n, nil
}

func (w *dbWriterAt) Close() error {
	if !w.written {
		return nil
	}

	// Validate file size and extension before writing to DB
	if err := checkIfValidFile(w.username, w.fileName, w.data); err != nil {
		return err
	}

	user, err := getUserByName(w.username)
	if err != nil {
		return err
	}

	// Check if file exists, update or create
	existingFile, err := getFileByName(w.username, w.fileName)
	if err == nil {
		// File exists, update it
		return updateFile(existingFile.ID, w.fileName, w.data)
	} else {
		// File doesn't exist, create it
		return newFile(user.ID, w.fileName, w.data)
	}
}

// dbFileInfo implements os.FileInfo for database files
type dbFileInfo struct {
	name     string
	size     int64
	modTime  time.Time
	isDir    bool
	fileName string
	username string
}

func (f *dbFileInfo) Name() string { return f.name }
func (f *dbFileInfo) Size() int64  { return f.size }
func (f *dbFileInfo) Mode() os.FileMode {
	if f.isDir {
		return os.ModeDir | 0755
	}
	return 0644
}
func (f *dbFileInfo) ModTime() time.Time { return f.modTime }
func (f *dbFileInfo) IsDir() bool        { return f.isDir }
func (f *dbFileInfo) Sys() interface{}   { return nil }

type listerat []os.FileInfo

// Modeled after strings.Reader's ReadAt() implementation
func (f listerat) ListAt(ls []os.FileInfo, offset int64) (int, error) {
	var n int
	if offset >= int64(len(f)) {
		return 0, io.EOF
	}
	n = copy(ls, f[offset:])
	if n < len(ls) {
		return n, io.EOF
	}
	return n, nil
}
