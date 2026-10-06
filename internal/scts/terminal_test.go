package scts

import (
	"errors"
	"fmt"
	"io"
	"slices"
	"testing"
)

type opType string

const (
	opTypeStdin  opType = "stdin"
	opTypeStdout opType = "stdout"
	opTypeStderr opType = "stderr"

	opTypeState opType = "state" // used for synchronization with other events
)

type operation struct {
	typ  opType
	data string
	err  error // honored when typ == [opTypeStdin].
}

func (o operation) String() string {
	if o.err != nil {
		return fmt.Sprintf("%v(%q, err=%v)", o.typ, o.data, o.err)
	}
	return fmt.Sprintf("%v(%q)", o.typ, o.data)
}

// testTerminal returns stdin, stdout and a stderr that assert reads and
// writes happen in the exact order given by ops.
// Call end to verify that all operations were consumed.
// Call updateState to consume a single [opTypeState].
func testTerminal(t *testing.T, ops []operation) (stdin io.Reader, stdout, stderr io.Writer, updateState func(name string), end func()) {
	ops = slices.Clone(ops)

	for _, op := range ops {
		if op.typ != opTypeStdin && op.err != nil {
			t.Fatalf("%v has err field set", op.typ)
		}
	}

	endCalled := false
	t.Cleanup(func() {
		if !endCalled {
			t.Error("testTerminal: end has not been called")
		}
	})

	stdin = &testTerminalReader{t, &ops}
	stdout = &testTerminalWriter{t, opTypeStdout, &ops}
	stderr = &testTerminalWriter{t, opTypeStderr, &ops}
	updateState = func(name string) {
		wantOp := operation{typ: opTypeState, data: name}
		if testing.Verbose() {
			t.Logf("testTerminal: %v", wantOp)
		}
		if len(ops) == 0 {
			t.Errorf("unexpected call to %v: no more operations", name)
			return
		}
		if op := ops[0]; op != wantOp {
			t.Errorf("got call %v; expected %v", wantOp, op)
			return
		}
		ops = ops[1:]
	}
	end = func() {
		endCalled = true
		if len(ops) != 0 {
			t.Errorf("not all operations were consumed: %v", ops)
		}
	}
	return
}

type testTerminalReader struct {
	t   *testing.T
	ops *[]operation
}

func (t *testTerminalReader) Read(buf []byte) (n int, err error) {
	if testing.Verbose() {
		defer func() {
			t.t.Logf("testTerminal: %v", operation{opTypeStdin, string(buf[:n]), err})
		}()
	}

	if len(*t.ops) == 0 {
		t.t.Errorf("unexpected stdin read request: no more operations")
		return 0, io.EOF
	}
	op := (*t.ops)[0]
	if op.typ != opTypeStdin {
		t.t.Errorf("got stdin read request, expected %v", op)
		return 0, io.EOF
	}
	n = copy(buf, op.data)
	op.data = op.data[n:]
	if len(op.data) == 0 {
		*t.ops = (*t.ops)[1:]
		err = op.err
	} else {
		(*t.ops)[0] = op
	}
	return n, err
}

type testTerminalWriter struct {
	t   *testing.T
	typ opType
	ops *[]operation
}

func (t *testTerminalWriter) Write(buf []byte) (int, error) {
	// text/tabwriter.Flush always issues a trailing zero byte-length Write to
	// the writer. It has no observable effect, so skip matching it against an
	// operation rather than requiring every text-output test case to declare
	// an empty op for it.
	if len(buf) == 0 {
		return 0, nil
	}

	if testing.Verbose() {
		t.t.Logf("testTerminal: %v", operation{t.typ, string(buf), nil})
	}

	if len(*t.ops) == 0 {
		t.t.Errorf("unexpected %v write: no more operations", operation{t.typ, string(buf), nil})
		return 0, errors.New("unexpected write")
	}
	op := (*t.ops)[0]
	if op.typ != t.typ {
		t.t.Errorf("got %v; expected %v", operation{t.typ, string(buf), nil}, op)
		return 0, errors.New("unexpected write")
	}
	if len(buf) > len(op.data) {
		t.t.Errorf("got %v; expected %v", operation{t.typ, string(buf), nil}, op)
		return 0, errors.New("unexpected write")
	}
	want := op.data[:len(buf)]
	if want != string(buf) {
		t.t.Errorf("got %v; expected %v", operation{t.typ, string(buf), nil}, op)
		return 0, errors.New("unexpected write")
	}
	op.data = op.data[len(buf):]
	if len(op.data) == 0 {
		*t.ops = (*t.ops)[1:]
	} else {
		(*t.ops)[0] = op
	}
	return len(buf), nil
}
