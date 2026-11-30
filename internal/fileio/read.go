package fileio

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

const DefaultMaxBytes = 64 * 1024

// DefaultLineLimit is the number of lines ReadLines returns when limit <= 0.
const DefaultLineLimit = 2000

// maxLineChars caps a single rendered line so minified files cannot blow up
// the context window.
const maxLineChars = 2000

// binarySniffBytes is how much of a file is inspected for NUL bytes.
const binarySniffBytes = 8 * 1024

func Read(path string, maxBytes int) (string, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return "", fmt.Errorf("path is empty")
	}

	abs, err := filepath.Abs(path)
	if err != nil {
		return "", fmt.Errorf("resolve path: %w", err)
	}

	info, err := os.Stat(abs)
	if err != nil {
		return "", fmt.Errorf("stat file: %w", err)
	}
	if info.IsDir() {
		return "", fmt.Errorf("path is a directory")
	}
	if maxBytes <= 0 {
		maxBytes = DefaultMaxBytes
	}
	if binary, err := isBinary(abs); err != nil {
		return "", err
	} else if binary {
		return "", fmt.Errorf("%s looks like a binary file (%d bytes); not displaying it as text", path, info.Size())
	}
	if info.Size() > int64(maxBytes) {
		return readTruncated(abs, maxBytes, info.Size())
	}

	data, err := os.ReadFile(abs)
	if err != nil {
		return "", fmt.Errorf("read file: %w", err)
	}
	return string(data), nil
}

func readTruncated(path string, maxBytes int, size int64) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", fmt.Errorf("open file: %w", err)
	}
	defer f.Close()

	buf := make([]byte, maxBytes)
	n, err := f.Read(buf)
	if err != nil && err != io.EOF {
		return "", fmt.Errorf("read file: %w", err)
	}
	content := string(buf[:n])
	return content + fmt.Sprintf("\n\n[truncated: showing first %d of %d bytes; read the rest with offset/limit]", maxBytes, size), nil
}

// isBinary reports whether the file starts with content containing a NUL
// byte, the same heuristic git and grep use.
func isBinary(path string) (bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return false, fmt.Errorf("open file: %w", err)
	}
	defer f.Close()
	buf := make([]byte, binarySniffBytes)
	n, err := io.ReadFull(f, buf)
	if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
		return false, fmt.Errorf("read file: %w", err)
	}
	return bytes.IndexByte(buf[:n], 0) >= 0, nil
}

// ReadLines returns up to limit lines starting at the 1-based line offset,
// each prefixed with its line number (cat -n style). Output is also capped at
// maxBytes; a trailing note tells the caller how to continue.
func ReadLines(path string, offset, limit, maxBytes int) (string, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return "", fmt.Errorf("path is empty")
	}
	info, err := os.Stat(path)
	if err != nil {
		return "", fmt.Errorf("stat file: %w", err)
	}
	if info.IsDir() {
		return "", fmt.Errorf("path is a directory")
	}
	if binary, err := isBinary(path); err != nil {
		return "", err
	} else if binary {
		return "", fmt.Errorf("%s looks like a binary file (%d bytes); not displaying it as text", path, info.Size())
	}
	if offset < 1 {
		offset = 1
	}
	if limit <= 0 {
		limit = DefaultLineLimit
	}
	if maxBytes <= 0 {
		maxBytes = DefaultMaxBytes
	}

	f, err := os.Open(path)
	if err != nil {
		return "", fmt.Errorf("open file: %w", err)
	}
	defer f.Close()

	r := bufio.NewReader(f)
	var sb strings.Builder
	lineNo, shown, last := 0, 0, 0
	more, byteCapped := false, false
	for {
		line, err := r.ReadString('\n')
		if line == "" && err != nil {
			if err != io.EOF {
				return "", fmt.Errorf("read file: %w", err)
			}
			break
		}
		lineNo++
		if lineNo < offset {
			if err == io.EOF {
				break
			}
			continue
		}
		if shown >= limit {
			more = true
			break
		}
		line = strings.TrimRight(line, "\r\n")
		if len(line) > maxLineChars {
			line = strings.ToValidUTF8(line[:maxLineChars], "") + "… [line truncated]"
		}
		entry := fmt.Sprintf("%6d\t%s\n", lineNo, line)
		if sb.Len()+len(entry) > maxBytes && shown > 0 {
			more, byteCapped = true, true
			break
		}
		sb.WriteString(entry)
		shown++
		last = lineNo
		if err == io.EOF {
			break
		}
	}
	if shown == 0 {
		if lineNo == 0 {
			return "(empty file)", nil
		}
		return "", fmt.Errorf("offset %d is past the end of the file (%d lines)", offset, lineNo)
	}
	out := strings.TrimRight(sb.String(), "\n")
	if more {
		reason := "line limit"
		if byteCapped {
			reason = "size limit"
		}
		out += fmt.Sprintf("\n\n[showing lines %d-%d (%s); continue with offset=%d]", offset, last, reason, last+1)
	}
	return out, nil
}

func Exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func IsReadable(path string) error {
	abs, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	info, err := os.Stat(abs)
	if err != nil {
		return err
	}
	if info.IsDir() {
		return fmt.Errorf("path is a directory")
	}
	f, err := os.Open(abs)
	if err != nil {
		return err
	}
	return f.Close()
}
