package cc

import (
	"context"
	"io"
	"strings"
	"time"

	"github.com/alexberardi/jarvis-server/internal/modules/cc/errands"
	"github.com/alexberardi/jarvis-server/internal/modules/notifications"
	"github.com/alexberardi/jarvis-server/internal/platform/settings"
)

// downloadKeep is how long an errand's download stays in the inbox (G5 decision 5).
const downloadKeep = 30 * 24 * time.Hour

// fileAttacher stores a file for an inbox item (the notifications module's UploadServerFile).
type fileAttacher interface {
	UploadServerFile(ctx context.Context, owner, householdID, name string, r io.Reader, keep time.Duration) (notifications.Attachment, error)
}

// keepDownloads moves what member uid's errand downloaded in Jarvis's browser into the errand's
// result (ComputerTasks.KeepDownloads): the allowed document types (decision Q8), within the
// inbox's caps, each deleted from the server once attached. The note names what it left out.
func (m *Module) keepDownloads(ctx context.Context, hh string, uid int64, names []string) ([]string, string) {
	up, ok := m.Notify.(fileAttacher)
	if !ok || m.browserExec == nil {
		return nil, ""
	}
	// What the result's card can carry: over it, the card goes without its files (errandCards),
	// and these would be gone, deleted from the server.
	room := m.settings.Int(ctx, notifications.SettingAttachmentMaxItemBytes, settings.Scope{})
	if room <= 0 {
		room = 50 << 20 // the inbox's default, when its settings aren't registered (tests)
	}
	var ids, notType, tooBig, failed []string
	for _, name := range names {
		if _, ok := notifications.FileTypeOf(name); !ok {
			notType = append(notType, name)
			continue
		}
		f, remove, err := m.browserExec.Download(uid, name)
		if err != nil {
			failed = append(failed, name)
			continue
		}
		fi, err := f.Stat()
		if err != nil || fi.Size() > room {
			f.Close()
			tooBig = append(tooBig, name)
			continue
		}
		a, err := up.UploadServerFile(ctx, errands.AttachmentOwner, hh, name, f, downloadKeep)
		f.Close()
		switch {
		case notifications.IsAttachmentError(err) && strings.Contains(err.Error(), "too large"):
			tooBig = append(tooBig, name)
		case err != nil:
			m.deps.Log.Warn("cc: couldn't keep a download", "name", name, "err", err)
			failed = append(failed, name)
		default:
			room -= a.Size
			ids = append(ids, a.ID)
			remove()
		}
	}
	var notes []string
	if len(ids) > 0 {
		// The model's summary says "in Downloads": Jarvis's, not the member's computer's.
		notes = append(notes, "Jarvis downloaded it in its own browser, not on your computer: the file is attached here and kept for 30 days.")
		if len(ids) > 1 {
			notes[0] = "Jarvis downloaded them in its own browser, not on your computer: the files are attached here and kept for 30 days."
		}
	}
	if len(notType) > 0 {
		notes = append(notes, "Left out "+strings.Join(notType, ", ")+": not a document type Jarvis keeps.")
	}
	if len(tooBig) > 0 {
		notes = append(notes, "Left out "+strings.Join(tooBig, ", ")+": too big for the inbox.")
	}
	if len(failed) > 0 {
		notes = append(notes, "Couldn't attach "+strings.Join(failed, ", ")+".")
	}
	return ids, strings.Join(notes, " ")
}
