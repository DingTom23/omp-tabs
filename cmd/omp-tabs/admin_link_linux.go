package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"sync"
)

// On Linux a request passes through three processes:
//
//	admin-mcp, beside the agent → the launcher → admin-broker, as root
//
// The first hop is a socket in the launcher's private folder, the second a
// pair of pipes that the broker inherits through sudo. Both carry frames, one
// JSON object each, with several requests under way at a time.
type frame struct {
	N       int           `json:"n,omitempty"` // pairs a reply or an answer with its request
	Hello   *adminHello   `json:"hello,omitempty"`
	Ready   bool          `json:"ready,omitempty"` // the broker runs as root
	Request *adminRequest `json:"request,omitempty"`
	Reply   *adminReply   `json:"reply,omitempty"`
	Ask     *adminAsk     `json:"ask,omitempty"` // the broker needs an approval
	Dismiss bool          `json:"dismiss,omitempty"`
	Answer  *int          `json:"answer,omitempty"`
}

// adminHello opens a connection from admin-mcp.
type adminHello struct {
	Channel string `json:"channel"` // OMP_TABS_CHANNEL of the tab it runs in
	Bypass  bool   `json:"bypass,omitempty"`
	Private bool   `json:"private,omitempty"`
}

type adminAsk struct {
	Instruction  string `json:"instruction"`
	Detail       string `json:"detail"`
	Footer       string `json:"footer"`
	Conversation bool   `json:"conversation,omitempty"`
}

var errLinkClosed = errors.New("connection closed")

type link struct {
	write   sync.Mutex
	out     io.Writer
	mu      sync.Mutex
	seq     int
	waiting map[int]chan frame
	gone    chan struct{} // closed once nothing more can be read
}

func newLink(out io.Writer) *link {
	return &link{out: out, waiting: map[int]chan frame{}, gone: make(chan struct{})}
}

func (l *link) alive() bool {
	select {
	case <-l.gone:
		return false
	default:
		return true
	}
}

func (l *link) send(f frame) error {
	data, err := json.Marshal(f)
	if err != nil {
		return err
	}
	l.write.Lock()
	defer l.write.Unlock()
	_, err = l.out.Write(append(data, '\n'))
	return err
}

// read delivers replies and answers to whoever waits for them and hands other
// frames to handle, in order, until the other side is gone.
func (l *link) read(in io.Reader, handle func(frame)) {
	defer close(l.gone)
	dec := json.NewDecoder(in)
	for {
		var f frame
		if dec.Decode(&f) != nil {
			return
		}
		if f.Reply == nil && f.Answer == nil {
			handle(f)
			continue
		}
		l.mu.Lock()
		ch := l.waiting[f.N]
		delete(l.waiting, f.N)
		l.mu.Unlock()
		if ch != nil {
			ch <- f
		}
	}
}

// exchange sends f and waits for its reply or answer. When ctx ends first it
// sends what withdraw returns for the frame's number.
func (l *link) exchange(ctx context.Context, f frame, withdraw func(n int) frame) (frame, error) {
	ch := make(chan frame, 1)
	l.mu.Lock()
	l.seq++
	f.N = l.seq
	l.waiting[f.N] = ch
	l.mu.Unlock()
	defer func() {
		l.mu.Lock()
		delete(l.waiting, f.N)
		l.mu.Unlock()
	}()
	if err := l.send(f); err != nil {
		return frame{}, err
	}
	select {
	case got := <-ch:
		return got, nil
	case <-l.gone:
		select {
		case got := <-ch:
			return got, nil
		default:
			return frame{}, errLinkClosed
		}
	case <-ctx.Done():
		_ = l.send(withdraw(f.N))
		return frame{}, ctx.Err()
	}
}

// call has the other side carry out r. Ending ctx withdraws the request.
func (l *link) call(ctx context.Context, r adminRequest) (adminReply, error) {
	f, err := l.exchange(ctx, frame{Request: &r}, func(int) frame {
		return frame{Request: &adminRequest{ID: r.ID, Op: "cancel"}}
	})
	if err != nil {
		return adminReply{}, err
	}
	if f.Reply == nil {
		return adminReply{}, errors.New("unexpected answer")
	}
	return *f.Reply, nil
}

// ask shows one approval on the other side and returns the user's choice.
func (l *link) ask(ctx context.Context, instruction, detail, footer string, conversation bool) int {
	q := &adminAsk{Instruction: instruction, Detail: detail, Footer: footer, Conversation: conversation}
	f, err := l.exchange(ctx, frame{Ask: q}, func(n int) frame { return frame{N: n, Dismiss: true} })
	if err != nil || f.Answer == nil {
		return choiceDeny
	}
	return *f.Answer
}
