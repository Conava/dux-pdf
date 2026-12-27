package backend

import (
	"context"
	"errors"
	"io/fs"
	"maps"
	"syscall"

	"github.com/duxlabs-dev/dux-go/ipc"
	"github.com/duxlabs-dev/dux-go/ipc/params"
	"github.com/duxlabs-dev/dux-go/log"

	"github.com/Conava/dux-pdf/core/internal/pathname"
	"github.com/Conava/dux-pdf/core/internal/session"
	"github.com/Conava/dux-pdf/core/internal/settings"
)

func (b *Backend) routes() *ipc.Mux {
	mux := ipc.NewMux()
	mux.Handle("version", b.handleVersion)
	mux.Handle("describe", func(_ context.Context, w *ipc.ConnWriter, req ipc.Request, _ *ipc.Subscriber) {
		w.Respond(req.ID, map[string]any{"methods": Methods})
	})
	for _, m := range b.modules {
		m.Routes(mux)
	}
	return mux
}

func (b *Backend) handleVersion(_ context.Context, w *ipc.ConnWriter, req ipc.Request, _ *ipc.Subscriber) {
	w.Respond(req.ID, map[string]any{"version": b.version, "apiVersion": APIVersion})
}

// A request without an id wants no answer.
func respond(w *ipc.ConnWriter, req ipc.Request, fields map[string]any) {
	if req.ID == 0 {
		return
	}
	answer := map[string]any{"ok": true}
	maps.Copy(answer, fields)
	w.Respond(req.ID, answer)
}

func respondError(w *ipc.ConnWriter, req ipc.Request, err error) {
	code := errorCode(err)
	log.Warnf("%s: %s: %v", req.Method, code, err)
	if req.ID == 0 {
		return
	}
	fields := map[string]any{"ok": false, "code": code, "message": err.Error()}
	var failed *session.Error
	if errors.As(err, &failed) && failed.Kept != "" {
		fields["kept"] = pathname.Text(failed.Kept)
	}
	if failed != nil && failed.Reason != "" {
		fields["reason"], fields["pages"] = failed.Reason, failed.Pages
		if len(failed.Pages) > 0 {
			fields["page"] = failed.Pages[0]
		}
	}
	var invalid *settings.InvalidError
	if errors.As(err, &invalid) {
		fields["setting"] = invalid.Setting
	}
	w.Respond(req.ID, fields)
}

// pathParam reads a path, or its address. The empty path means that none was given.
func pathParam(p map[string]any, key string) (string, error) {
	text, isText := p[key].(string)
	if !isText && p[key] != nil {
		return "", codedError{"INVALID", key + ": not a string"}
	}
	return parsePath(key, text)
}

func requiredPath(p map[string]any) (string, error) {
	if _, err := params.StringNonEmpty(p, "path"); err != nil {
		return "", codedError{"INVALID", err.Error()}
	}
	return pathParam(p, "path")
}

// pathList refuses the whole list when one address is bad.
func pathList(p map[string]any, key string) ([]string, error) {
	list := params.StringSlice(p, key)
	for i, text := range list {
		path, err := parsePath(key, text)
		if err != nil {
			return nil, err
		}
		list[i] = path
	}
	return list, nil
}

// The message leaves out the address, which can be very long.
func parsePath(key, text string) (string, error) {
	path, err := pathname.Parse(text)
	if err != nil {
		return "", codedError{"INVALID", key + ": " + err.Error()}
	}
	return path, nil
}

func pathTexts(list []string) []string {
	texts := make([]string, len(list))
	for i, path := range list {
		texts[i] = pathname.Text(path)
	}
	return texts
}

type codedError struct {
	code    string
	message string
}

func (e codedError) Error() string { return e.message }
func (e codedError) Code() string  { return e.code }

func errorCode(err error) string {
	var coded interface{ Code() string }
	switch {
	case errors.As(err, &coded):
		return coded.Code()
	case errors.Is(err, fs.ErrNotExist):
		return "NOTFOUND"
	case errors.Is(err, fs.ErrPermission):
		return "EACCES"
	case errors.Is(err, syscall.ENOSPC):
		return "NOSPACE"
	case errors.Is(err, context.Canceled):
		return "CANCELED"
	case errors.Is(err, context.DeadlineExceeded):
		return "TIMEOUT"
	}
	return "EIO"
}
