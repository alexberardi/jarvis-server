package notifications

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"path"
	"strings"
	"time"
	"unicode/utf8"
)

// FileType is a kind of file jarvisd attaches for an errand (G5 decision Q8: common documents):
// the mime it is served as, and what its content has to start with.
type FileType struct {
	Mime string
	kind string // pdf | zip | ole | text | media
}

// fileTypes are the allowed files by extension. Anything else (installers, scripts) is left out.
var fileTypes = map[string]FileType{
	".pdf":  {"application/pdf", "pdf"},
	".csv":  {"text/csv", "text"},
	".txt":  {"text/plain", "text"},
	".doc":  {"application/msword", "ole"},
	".xls":  {"application/vnd.ms-excel", "ole"},
	".ppt":  {"application/vnd.ms-powerpoint", "ole"},
	".docx": {"application/vnd.openxmlformats-officedocument.wordprocessingml.document", "zip"},
	".xlsx": {XLSXMime, "zip"},
	".pptx": {"application/vnd.openxmlformats-officedocument.presentationml.presentation", "zip"},
	".odt":  {"application/vnd.oasis.opendocument.text", "zip"},
	".ods":  {"application/vnd.oasis.opendocument.spreadsheet", "zip"},
	".odp":  {"application/vnd.oasis.opendocument.presentation", "zip"},
	".zip":  {"application/zip", "zip"},
	".png":  {"image/png", "media"},
	".jpg":  {"image/jpeg", "media"},
	".jpeg": {"image/jpeg", "media"},
	".gif":  {"image/gif", "media"},
	".webp": {"image/webp", "media"},
	".mp4":  {"video/mp4", "media"}, // a porch clip (porch-feed D6)
}

// FileTypeOf is the type a file named name is attached as; false when it isn't allowed.
func FileTypeOf(name string) (FileType, bool) {
	t, ok := fileTypes[strings.ToLower(path.Ext(name))]
	return t, ok
}

// fits is whether content starting with head is what the type says: a renamed installer is no
// PDF. sniffed is sniffMedia's answer for head.
func (t FileType) fits(head []byte, sniffed string) bool {
	switch t.kind {
	case "pdf":
		return bytes.HasPrefix(head, []byte("%PDF-"))
	case "zip":
		return bytes.HasPrefix(head, []byte("PK\x03\x04")) || bytes.HasPrefix(head, []byte("PK\x05\x06"))
	case "ole":
		return bytes.HasPrefix(head, []byte("\xD0\xCF\x11\xE0\xA1\xB1\x1A\xE1"))
	case "text":
		// UTF-8 text with no NULs; head may end inside a rune (cut at sniffBytes).
		for cut := 0; cut < utf8.UTFMax && cut <= len(head); cut++ {
			if utf8.Valid(head[:len(head)-cut]) {
				return bytes.IndexByte(head, 0) < 0
			}
		}
		return false
	case "media":
		return sniffed == t.Mime
	}
	return false
}

type fileUpload struct {
	name string
	typ  FileType
	keep time.Duration
}

// UploadServerFile stores a file jarvisd attaches to an item it creates next: one of the
// allowed types (FileTypeOf), named name, served as a download, and dropped by the cleanup
// sweep after keep (0: kept with its item). The same caps as any attachment apply.
func (m *Module) UploadServerFile(ctx context.Context, owner, householdID, name string, r io.Reader, keep time.Duration) (Attachment, error) {
	name = path.Base(strings.ReplaceAll(name, `\`, "/"))
	t, ok := FileTypeOf(name)
	if !ok {
		return Attachment{}, attachmentErr(http.StatusUnsupportedMediaType, "%s isn't a document type Jarvis keeps", name)
	}
	return m.uploadAttachment(ctx, owner, householdID, "", r, true, &fileUpload{name: name, typ: t, keep: keep})
}
