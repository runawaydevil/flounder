// SFTP server for users with Flounder accounts
//
//	A lot of this is copied from SFTPGo, but simplified for our use case.
package main

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"io"
	"io/ioutil"
	"log"
	"net"
	"os"
	"path"
	"runtime/debug"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

type Connection struct {
	User string
}

func (con *Connection) Fileread(request *sftp.Request) (io.ReaderAt, error) {
	// Get file from database
	fileName := cleanPath(request.Filepath)
	file, err := getFileByName(con.User, fileName)
	if err != nil {
		return nil, err
	}
	
	// Return a bytes reader that implements ReaderAt
	return &bytesReaderAt{data: file.Content}, nil
}

func (conn *Connection) Filewrite(request *sftp.Request) (io.WriterAt, error) {
	// check user perms -- cant write others files
	fileName := cleanPath(request.Filepath)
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
	dirPath := cleanPath(request.Filepath)
	switch request.Method {
	case "List":
		files, err := getFilesInDirectory(conn.User, dirPath)
		if err != nil {
			return nil, err
		}
		
		var fileInfos []os.FileInfo
		for _, file := range files {
			fileInfos = append(fileInfos, &dbFileInfo{
				name:    path.Base(file.Name),
				size:    0, // Will be calculated if needed
				modTime: file.UpdatedTime,
				isDir:   false,
				fileName: file.Name,
				username: conn.User,
			})
		}
		return listerat(fileInfos), nil
	case "Stat":
		file, err := getFileByName(conn.User, dirPath)
		if err != nil {
			return nil, err
		}
		
		fileInfo := &dbFileInfo{
			name:     path.Base(file.Name),
			size:     int64(len(file.Content)),
			modTime:  file.Updated,
			isDir:    false,
			fileName: file.Name,
			username: conn.User,
		}
		return listerat([]os.FileInfo{fileInfo}), nil
	}
	return nil, fmt.Errorf("Invalid command")
}

func (conn *Connection) Filecmd(request *sftp.Request) error {
	// remove, rename operations on database
	filePath := cleanPath(request.Filepath)
	targetPath := cleanPath(request.Target)
	
	switch request.Method {
	case "Remove":
		file, err := getFileByName(conn.User, filePath)
		if err != nil {
			return err
		}
		return deleteFile(file.ID)
	case "Mkdir":
		// Directories don't exist in database, just return success
		return nil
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

	// TODO generate key automatically
	if _, err := os.Stat(c.HostKeyPath); os.IsNotExist(err) {
		// path/to/whatever does not exist
		log.Println("Host key not found, generating host key")
		err := GenerateRSAKeys()
		if err != nil {
			log.Fatal(err)
		}
	}

	privateBytes, err := ioutil.ReadFile(c.HostKeyPath)
	if err != nil {
		log.Fatal("Failed to load private key", err)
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

// GenerateRSAKeys generate rsa private and public keys and write the
// private key to specified file and the public key to the specified
// file adding the .pub suffix
func GenerateRSAKeys() error {
	key, err := rsa.GenerateKey(rand.Reader, 4096)
	if err != nil {
		return err
	}

	o, err := os.OpenFile(c.HostKeyPath, os.O_RDWR|os.O_CREATE|os.O_TRUNC, 0600)
	if err != nil {
		return err
	}
	defer o.Close()

	priv := &pem.Block{
		Type:  "RSA PRIVATE KEY",
		Bytes: x509.MarshalPKCS1PrivateKey(key),
	}

	if err := pem.Encode(o, priv); err != nil {
		return err
	}

	pub, err := ssh.NewPublicKey(&key.PublicKey)
	if err != nil {
		return err
	}
	return ioutil.WriteFile(c.HostKeyPath+".pub", ssh.MarshalAuthorizedKey(pub), 0600)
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
	
	// Expand data slice if necessary
	end := off + int64(len(p))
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

func (f *dbFileInfo) Name() string       { return f.name }
func (f *dbFileInfo) Size() int64        { 
	if f.size == 0 && !f.isDir {
		// Lazy load size from database
		file, err := getFileByName(f.username, f.fileName)
		if err == nil {
			f.size = int64(len(file.Content))
		}
	}
	return f.size 
}
func (f *dbFileInfo) Mode() os.FileMode  { 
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
