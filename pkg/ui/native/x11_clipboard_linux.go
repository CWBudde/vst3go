//go:build linux

package native

import (
	"errors"
	"sync"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/xproto"
)

const x11UTF8String = "UTF8_STRING"

// x11Clipboard holds the process-wide CLIPBOARD owner. Every editor copies
// through it rather than owning the selection with its own window, so the
// text survives the editor: closing an editor destroys its window and its
// connection, and X drops a selection whose owner window goes away.
//
// The owner starts with the first copy and shuts down, closing its
// connection, when another client takes the selection. A copy after that
// starts a new one. An idle connection is not kept, so a host that opens and
// closes editors without copying holds no extra connection.
//
// mu guards owner and the owner's text and closed fields. Editors call in
// from the host UI thread, and the owner's goroutine answers other clients.
var x11Clipboard struct {
	mu    sync.Mutex
	owner *x11ClipboardOwner
}

// x11ClipboardOwner owns CLIPBOARD with an unmapped InputOnly window on a
// connection of its own, and serves the copied text from a goroutine.
type x11ClipboardOwner struct {
	conn  *xgb.Conn
	win   xproto.Window
	atoms struct {
		clipboard, utf8, targets, text xproto.Atom
	}
	done chan struct{} // closed when the goroutine has returned

	text   string // the copied text, guarded by x11Clipboard.mu
	closed bool   // the connection is closed, guarded by x11Clipboard.mu
}

// setX11Clipboard makes the process-wide owner own CLIPBOARD with text,
// starting the owner if none runs. An owner whose connection broke before its
// goroutine noticed is replaced once.
func setX11Clipboard(text string) error {
	x11Clipboard.mu.Lock()
	defer x11Clipboard.mu.Unlock()
	for {
		o := x11Clipboard.owner
		fresh := o == nil
		if fresh {
			var err error
			if o, err = newX11ClipboardOwner(); err != nil {
				return err
			}
			x11Clipboard.owner = o
			go o.serve()
		}
		xproto.SetSelectionOwner(o.conn, o.win, o.atoms.clipboard, xproto.TimeCurrentTime)
		r, err := xproto.GetSelectionOwner(o.conn, o.atoms.clipboard).Reply()
		if err == nil && r.Owner == o.win {
			o.text = text
			return nil
		}
		// The owner holds nothing now, or its connection broke.
		o.shutdown()
		if err == nil || fresh {
			return errors.New("native: clipboard ownership refused")
		}
	}
}

func newX11ClipboardOwner() (*x11ClipboardOwner, error) {
	quietXGB()
	conn, err := xgb.NewConn()
	if err != nil {
		return nil, err
	}
	o := &x11ClipboardOwner{conn: conn, done: make(chan struct{})}
	names := []string{"CLIPBOARD", x11UTF8String, "TARGETS", "TEXT"}
	atoms := []*xproto.Atom{&o.atoms.clipboard, &o.atoms.utf8, &o.atoms.targets, &o.atoms.text}
	cookies := make([]xproto.InternAtomCookie, len(names))
	for i, n := range names {
		cookies[i] = xproto.InternAtom(conn, false, uint16(len(n)), n)
	}
	for i, c := range cookies {
		r, replyErr := c.Reply()
		if replyErr != nil {
			conn.Close()
			return nil, replyErr
		}
		*atoms[i] = r.Atom
	}
	if o.win, err = xproto.NewWindowId(conn); err == nil {
		// Selection events reach the owner window without an event mask.
		root := xproto.Setup(conn).DefaultScreen(conn).Root
		err = xproto.CreateWindowChecked(conn, 0, o.win, root, -1, -1, 1, 1, 0, xproto.WindowClassInputOnly, 0,
			xproto.CwOverrideRedirect, []uint32{1}).Check()
	}
	if err != nil {
		conn.Close()
		return nil, err
	}
	return o, nil
}

// serve answers selection events until the connection closes.
func (o *x11ClipboardOwner) serve() {
	defer close(o.done)
	for {
		ev, err := o.conn.WaitForEvent()
		if ev == nil && err == nil {
			break
		}
		switch e := ev.(type) {
		case xproto.SelectionRequestEvent:
			o.supply(e)
		case xproto.SelectionClearEvent:
			o.clear(e)
		}
	}
	// The server may have closed the connection.
	x11Clipboard.mu.Lock()
	o.closed, o.text = true, ""
	if x11Clipboard.owner == o {
		x11Clipboard.owner = nil
	}
	x11Clipboard.mu.Unlock()
}

// clear shuts the owner down once another client owns CLIPBOARD. A copy may
// have taken the selection back since the server sent e, and xgb drops the
// flag that marks a sent event, so the server's current owner decides.
func (o *x11ClipboardOwner) clear(e xproto.SelectionClearEvent) {
	if e.Owner != o.win || e.Selection != o.atoms.clipboard {
		return
	}
	x11Clipboard.mu.Lock()
	defer x11Clipboard.mu.Unlock()
	if o.closed {
		return
	}
	if r, err := xproto.GetSelectionOwner(o.conn, o.atoms.clipboard).Reply(); err == nil && r.Owner == o.win {
		return
	}
	o.shutdown()
}

// shutdown drops the text and closes the connection, which ends serve.
// x11Clipboard.mu must be held.
func (o *x11ClipboardOwner) shutdown() {
	o.closed, o.text = true, ""
	if x11Clipboard.owner == o {
		x11Clipboard.owner = nil
	}
	o.conn.Close() // also destroys the window
}

// supply answers a request for the text: TARGETS, UTF8_STRING, STRING
// (Latin-1, other characters as '?') and TEXT (STRING when that keeps every
// character, else UTF8_STRING). Other targets are refused.
func (o *x11ClipboardOwner) supply(r xproto.SelectionRequestEvent) {
	x11Clipboard.mu.Lock()
	text := o.text
	x11Clipboard.mu.Unlock()
	c := o.conn
	reply := xproto.SelectionNotifyEvent{Time: r.Time, Requestor: r.Requestor, Selection: r.Selection, Target: r.Target}
	property := r.Property
	if property == 0 {
		property = r.Target
	}
	put := func(kind xproto.Atom, data []byte) {
		xproto.ChangeProperty(c, xproto.PropModeReplace, r.Requestor, property, kind, 8, uint32(len(data)), data)
		reply.Property = property
	}
	if text != "" && r.Owner == o.win && r.Selection == o.atoms.clipboard {
		switch r.Target {
		case o.atoms.targets:
			targets := []xproto.Atom{o.atoms.targets, o.atoms.utf8, xproto.AtomString, o.atoms.text}
			data := make([]byte, 4*len(targets))
			for i, a := range targets {
				xgb.Put32(data[4*i:], uint32(a))
			}
			xproto.ChangeProperty(c, xproto.PropModeReplace, r.Requestor, property, xproto.AtomAtom, 32,
				uint32(len(targets)), data)
			reply.Property = property
		case o.atoms.utf8:
			put(o.atoms.utf8, []byte(text))
		case xproto.AtomString:
			put(xproto.AtomString, latin1Bytes(text))
		case o.atoms.text:
			if isLatin1(text) {
				put(xproto.AtomString, latin1Bytes(text))
			} else {
				put(o.atoms.utf8, []byte(text))
			}
		}
	}
	xproto.SendEvent(c, false, r.Requestor, xproto.EventMaskNoEvent, string(reply.Bytes()))
}

func isLatin1(s string) bool {
	for _, r := range s {
		if r > 0xff {
			return false
		}
	}
	return true
}
