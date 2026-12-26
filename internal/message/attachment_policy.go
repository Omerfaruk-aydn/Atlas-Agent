package message

import (
	"bytes"
	"fmt"
	"mime"
	"path/filepath"
	"strings"
)

// Attachment policy shared by every client-facing surface (web gateway,
// desktop shell, phone gateway). Attachments are files the model reads or the
// agent inspects; they are never executed. Executable installers, libraries
// and disk images stay refused while images, audio, video, PDF, office
// documents, archives, text and arbitrary data files are accepted.

var attachmentExtensionMimes = map[string]string{
	// Images.
	".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg",
	".gif": "image/gif", ".webp": "image/webp", ".bmp": "image/bmp",
	".avif": "image/avif", ".tif": "image/tiff", ".tiff": "image/tiff",
	".svg": "image/svg+xml",
	// Audio.
	".mp3": "audio/mpeg", ".wav": "audio/wav", ".m4a": "audio/mp4",
	".aac": "audio/aac", ".ogg": "audio/ogg", ".oga": "audio/ogg",
	".opus": "audio/opus", ".flac": "audio/flac", ".wma": "audio/x-ms-wma",
	".aiff": "audio/aiff", ".aif": "audio/aiff",
	// Video.
	".mp4": "video/mp4", ".m4v": "video/mp4", ".webm": "video/webm",
	".mov": "video/quicktime", ".mkv": "video/x-matroska",
	".avi": "video/x-msvideo", ".mpeg": "video/mpeg", ".mpg": "video/mpeg",
	".wmv": "video/x-ms-wmv", ".flv": "video/x-flv", ".3gp": "video/3gpp",
	".ogv": "video/ogg",
	// Documents and archives.
	".pdf":  "application/pdf",
	".doc":  "application/msword",
	".docx": "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
	".xls":  "application/vnd.ms-excel",
	".xlsx": "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
	".ppt":  "application/vnd.ms-powerpoint",
	".pptx": "application/vnd.openxmlformats-officedocument.presentationml.presentation",
	".odt":  "application/vnd.oasis.opendocument.text",
	".ods":  "application/vnd.oasis.opendocument.spreadsheet",
	".odp":  "application/vnd.oasis.opendocument.presentation",
	".rtf":  "application/rtf",
	".epub": "application/epub+zip",
	".zip":  "application/zip",
	".rar":  "application/vnd.rar",
	".7z":   "application/x-7z-compressed",
	".tar":  "application/x-tar",
	".gz":   "application/gzip",
	".bz2":  "application/x-bzip2",
	".xz":   "application/x-xz",
	// Text-ish formats whose MIME is often missing.
	".json": "application/json", ".jsonl": "application/json",
	".yaml": "application/yaml", ".yml": "application/yaml",
	".xml": "application/xml", ".csv": "text/csv", ".tsv": "text/tab-separated-values",
	".md": "text/markdown", ".txt": "text/plain", ".log": "text/plain",
	".go": "text/plain", ".py": "text/plain", ".js": "text/plain",
	".ts": "text/plain", ".tsx": "text/plain", ".jsx": "text/plain",
	".html": "text/html", ".css": "text/css", ".sql": "text/plain",
}

var blockedAttachmentExtensions = map[string]bool{
	".exe": true, ".com": true, ".scr": true, ".pif": true, ".cpl": true,
	".msi": true, ".msp": true, ".mst": true, ".dll": true, ".sys": true,
	".drv": true, ".ocx": true, ".jar": true, ".jnlp": true, ".lnk": true,
	".hta": true, ".reg": true, ".iso": true, ".img": true, ".vhd": true,
	".vhdx": true, ".dmg": true, ".cab": true, ".appx": true, ".msix": true,
	".msixbundle": true, ".appxbundle": true, ".gadget": true, ".svg": true,
}

var blockedAttachmentMimes = map[string]bool{
	"application/x-msdownload":                      true,
	"application/x-dosexec":                         true,
	"application/x-msdos-program":                   true,
	"application/x-executable":                      true,
	"application/x-ms-installer":                    true,
	"application/x-msi":                             true,
	"application/vnd.microsoft.portable-executable": true,
	"application/x-apple-diskimage":                 true,
	"application/x-shockwave-flash":                 true,
	"image/svg+xml":                                 true,
}

// NormalizeAttachmentMime returns a clean, parameter-free MIME type. When the
// client supplied no useful type (empty or application/octet-stream), the
// file name extension fills it in so providers and tools see what the file is.
func NormalizeAttachmentMime(raw, name string) string {
	m := strings.ToLower(strings.TrimSpace(raw))
	if parsed, _, err := mime.ParseMediaType(m); err == nil && parsed != "" {
		m = strings.ToLower(parsed)
	}
	if i := strings.IndexByte(m, ';'); i >= 0 {
		m = strings.TrimSpace(m[:i])
	}
	switch m {
	case "image/jpg":
		m = "image/jpeg"
	case "audio/mp3":
		m = "audio/mpeg"
	case "audio/wave", "audio/x-wav":
		m = "audio/wav"
	case "audio/x-m4a":
		m = "audio/mp4"
	case "text/json":
		m = "application/json"
	}
	if m == "" || m == "application/octet-stream" {
		if byExt := attachmentExtensionMimes[strings.ToLower(filepath.Ext(name))]; byExt != "" {
			return byExt
		}
	}
	if m == "" {
		return "application/octet-stream"
	}
	return m
}

// IsExecutableContent reports whether the bytes start with a native
// executable or script-container signature that must never be accepted as an
// attachment, even when the client claims another type or name.
func IsExecutableContent(data []byte) bool {
	if len(data) < 2 {
		return false
	}
	prefixes := [][]byte{
		[]byte("MZ"),               // PE/DOS
		[]byte("\x7fELF"),          // ELF
		[]byte("\xfe\xed\xfa\xce"), // Mach-O 32 BE
		[]byte("\xce\xfa\xed\xfe"), // Mach-O 32 LE
		[]byte("\xfe\xed\xfa\xcf"), // Mach-O 64 BE
		[]byte("\xcf\xfa\xed\xfe"), // Mach-O 64 LE
		[]byte("\xca\xfe\xba\xbe"), // Mach-O fat / Java class
	}
	for _, prefix := range prefixes {
		if bytes.HasPrefix(data, prefix) {
			return true
		}
	}
	return false
}

// AllowedAttachment reports whether a file with this name and normalized MIME
// type may be attached. Executables, libraries, installers, disk images and
// SVG (active content) are refused; everything else is allowed.
func AllowedAttachment(mimeType, name string) bool {
	m := NormalizeAttachmentMime(mimeType, name)
	if blockedAttachmentMimes[m] {
		return false
	}
	if blockedAttachmentExtensions[strings.ToLower(filepath.Ext(name))] {
		return false
	}
	return true
}

// AttachmentSummary describes a non-text attachment in one short line for the
// model, so even a provider that cannot read a media type still knows the
// user attached a file and what it was.
func AttachmentSummary(fileName, mimeType string, size int) string {
	if fileName == "" {
		fileName = "attachment"
	}
	if mimeType == "" {
		mimeType = "application/octet-stream"
	}
	return "Attached file: " + fileName + " (" + mimeType + ", " + humanBytes(size) + ")"
}

func humanBytes(n int) string {
	switch {
	case n >= 1<<20:
		return trimFloat(float64(n)/(1<<20)) + " MB"
	case n >= 1<<10:
		return trimFloat(float64(n)/(1<<10)) + " KB"
	default:
		return trimFloat(float64(n)) + " B"
	}
}

func trimFloat(v float64) string {
	s := fmt.Sprintf("%.1f", v)
	return strings.TrimSuffix(s, ".0")
}
