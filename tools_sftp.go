package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/pkg/sftp"
)

// copyFileSftp uploads a local file to remote via SFTP.
func copyFileSftp(sftpClient *sftp.Client, localPath, remotePath string) error {
	localFile, err := os.Open(localPath)
	if err != nil {
		return fmt.Errorf("open local: %w", err)
	}
	defer func() { _ = localFile.Close() }()

	remoteFile, err := sftpClient.Create(remotePath)
	if err != nil {
		return fmt.Errorf("create remote: %w", err)
	}
	defer func() { _ = remoteFile.Close() }()

	_, err = io.Copy(remoteFile, localFile)
	return err
}

// copyFileFromSftp downloads a remote file to local via SFTP.
func copyFileFromSftp(sftpClient *sftp.Client, remotePath, localPath string) error {
	remoteFile, err := sftpClient.Open(remotePath)
	if err != nil {
		return fmt.Errorf("open remote: %w", err)
	}
	defer func() { _ = remoteFile.Close() }()

	localFile, err := os.Create(localPath)
	if err != nil {
		return fmt.Errorf("create local: %w", err)
	}
	defer func() { _ = localFile.Close() }()

	_, err = io.Copy(localFile, remoteFile)
	return err
}

// walkRemoteDirCopy recursively walks a remote directory and copies files locally.
func walkRemoteDirCopy(sftpClient *sftp.Client, remoteDir, localDir string, filesCopied *int, bytesCopied *int64) error {
	entries, err := sftpClient.ReadDir(remoteDir)
	if err != nil {
		return fmt.Errorf("readdir %s: %w", remoteDir, err)
	}

	for _, entry := range entries {
		remotePath := filepath.Join(remoteDir, entry.Name())
		localPath := filepath.Join(localDir, entry.Name())

		if entry.IsDir() {
			if err := os.MkdirAll(localPath, 0o755); err != nil {
				return fmt.Errorf("mkdir %s: %w", localPath, err)
			}
			if err := walkRemoteDirCopy(sftpClient, remotePath, localPath, filesCopied, bytesCopied); err != nil {
				return err
			}
		} else {
			if err := os.MkdirAll(filepath.Dir(localPath), 0o755); err != nil {
				return fmt.Errorf("mkdir %s: %w", filepath.Dir(localPath), err)
			}
			if err := copyFileFromSftp(sftpClient, remotePath, localPath); err != nil {
				return err
			}
			*filesCopied++
			*bytesCopied += entry.Size()
		}
	}
	return nil
}

// truncateToSecond truncates a time to 1-second precision. SFTP transmits
// modification times with only 1-second resolution, so truncating local modtimes
// to the same precision before comparison avoids false "newer" detection on
// unchanged files (whose nanosecond modtimes would otherwise always be > the
// SFTP-truncated remote modtime).
func truncateToSecond(t time.Time) time.Time {
	return t.Truncate(time.Second)
}

// walkRemoteDirTimes recursively walks a remote directory and returns a map of
// relative file paths to their modification times.
func walkRemoteDirTimes(sftpClient *sftp.Client, remoteDir string) (map[string]time.Time, error) {
	result := make(map[string]time.Time)
	err := walkRemoteDirTimesRec(sftpClient, remoteDir, remoteDir, &result)
	if err != nil {
		return nil, err
	}
	return result, nil
}

func walkRemoteDirTimesRec(sftpClient *sftp.Client, baseDir, currentDir string, result *map[string]time.Time) error {
	entries, err := sftpClient.ReadDir(currentDir)
	if err != nil {
		return fmt.Errorf("readdir %s: %w", currentDir, err)
	}
	for _, entry := range entries {
		fullPath := filepath.Join(currentDir, entry.Name())
		if entry.IsDir() {
			if err := walkRemoteDirTimesRec(sftpClient, baseDir, fullPath, result); err != nil {
				return err
			}
		} else {
			rel, _ := filepath.Rel(baseDir, fullPath)
			(*result)[rel] = entry.ModTime()
		}
	}
	return nil
}
