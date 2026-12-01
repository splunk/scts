package textoutput

import (
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
)

type valueStringer struct{ _ func() }
type ptrStringer struct{ _ func() }

func (s valueStringer) String() string { return "valueStringer" }
func (s *ptrStringer) String() string  { return "ptrStringer" }

func cutFirstNewline(s string) string {
	before, after, ok := strings.Cut(s, "\n")
	if ok {
		return after
	}
	return before
}

func testCase[T any](t *testing.T, name string, val T, wantElement, wantSlice string) {
	t.Helper()

	t.Run(name, func(t *testing.T) {
		t.Helper()

		var got strings.Builder
		if err := MarshalElement(&got, val); err != nil {
			t.Fatal(err)
		}
		if diff := cmp.Diff(wantElement, got.String()); diff != "" {
			t.Errorf("MarshalElement(%#v) mismatch (-want +got):\n%s", val, diff)
		}

		got.Reset()

		if err := MarshalSlice(&got, []T{val}); err != nil {
			t.Fatal(err)
		}
		if diff := cmp.Diff(wantSlice, got.String()); diff != "" {
			t.Errorf("MarshalSlice(%#v) mismatch (-want +got):\n%s", []T{val}, diff)
		}
	})
}

func TestTextOutput(t *testing.T) {
	testCase(t, "empty struct", struct{}{}, "\n", "\n\n")
	testCase(t, "unexported fields zero val", struct {
		a string
	}{}, "\n", "\n\n")
	testCase(t, "unexported fields with val", struct {
		a string
	}{"foo"}, "\n", "\n\n")

	testCase(t, "single element", struct {
		Foo string
	}{"foo value"}, "Foo foo value\n", "Foo\nfoo value\n")
	testCase(t, "two elements", struct {
		Foo    string
		FooBar string
	}{"foo value", "foo bar value"}, cutFirstNewline(`
Foo    foo value
FooBar foo bar value
`), cutFirstNewline(`
Foo       FooBar
foo value foo bar value
`))

	testCase(t, "non-nil pointer", struct {
		FooPtr *string
	}{new("foo value")}, "FooPtr foo value\n", "FooPtr\nfoo value\n")
	testCase(t, "nil pointer", struct {
		FooPtr *string
	}{nil}, "\n", "FooPtr\n \n")

	testCase(t, "field rename", struct {
		Foo string `text:"bar"`
	}{"foo value"}, "bar foo value\n", "bar\nfoo value\n")

	{
		type foo struct {
			A string
		}
		testCase(t, "embed single field", struct {
			Foo foo `text:",embed"`
		}{foo{A: "embed value"}}, "A embed value\n", "A\nembed value\n")
	}

	{
		type foo struct {
			Alpha string
			Beta  string
		}
		testCase(t, "embed multiple fields", struct {
			Foo foo `text:",embed"`
			Bar string
		}{
			Foo: foo{
				Alpha: "alpha value",
				Beta:  "beta value",
			},
			Bar: "bar value",
		}, cutFirstNewline(`
Alpha alpha value
Beta  beta value
Bar   bar value
`),
			cutFirstNewline(`
Alpha       Beta       Bar
alpha value beta value bar value
`),
		)
	}

	{
		type foo struct {
			Bar string
			Baz string
		}
		testCase(t, "non-nil emebeded pointer", struct {
			Foo *foo `text:",embed"`
		}{&foo{"foo value", "baz value"}}, cutFirstNewline(`
Bar foo value
Baz baz value
`,
		),
			cutFirstNewline(`
Bar       Baz
foo value baz value
`))
		testCase(t, "nil emebeded pointer", struct {
			Foo *foo `text:",embed"`
		}{nil}, "\n", "Bar Baz\n     \n")
	}

	{
		type foo struct {
			Foo string
		}
		testCase(t, "ignore field", struct {
			Foo                  string `text:"-"`
			UnsupportedFieldtype any    `text:"-"` // Does not panic (unsupported type), since field is ignored.
			Bar                  foo    `text:"-"` // Does not panic (missing embed), since field is ignored.
		}{"foo value", "unexported value", foo{}}, "\n", "\n\n")
	}

	{
		type base struct {
			ID   string
			Name string
		}
		type derived struct {
			base
			Extra string
		}
		testCase(t, "struct embedding", derived{base{"id-1", "Alice"}, "extra val"},
			cutFirstNewline(`
ID    id-1
Name  Alice
Extra extra val
`),
			cutFirstNewline(`
ID   Name  Extra
id-1 Alice extra val
`))
	}

	testCase(t, "bool true", struct{ Active bool }{true}, "Active true\n", "Active\ntrue\n")
	testCase(t, "bool false", struct{ Active bool }{false}, "Active false\n", "Active\nfalse\n")
	testCase(t, "int", struct{ N int }{-42}, "N -42\n", "N\n-42\n")
	testCase(t, "int8", struct{ N int8 }{-8}, "N -8\n", "N\n-8\n")
	testCase(t, "int16", struct{ N int16 }{-16}, "N -16\n", "N\n-16\n")
	testCase(t, "int32", struct{ N int32 }{-32}, "N -32\n", "N\n-32\n")
	testCase(t, "int64", struct{ N int64 }{-64}, "N -64\n", "N\n-64\n")
	testCase(t, "uint", struct{ N uint }{42}, "N 42\n", "N\n42\n")
	testCase(t, "uint8", struct{ N uint8 }{8}, "N 8\n", "N\n8\n")
	testCase(t, "uint16", struct{ N uint16 }{16}, "N 16\n", "N\n16\n")
	testCase(t, "uint32", struct{ N uint32 }{32}, "N 32\n", "N\n32\n")
	testCase(t, "uint64", struct{ N uint64 }{64}, "N 64\n", "N\n64\n")

	testCase(t, "value fmt.Stringer", struct{ N valueStringer }{valueStringer{}}, "N valueStringer\n", "N\nvalueStringer\n")
	testCase(t, "*value fmt.Stringer", struct{ N *valueStringer }{&valueStringer{}}, "N valueStringer\n", "N\nvalueStringer\n")
	testCase(t, "*pointer fmt.Stringer", struct{ N *ptrStringer }{&ptrStringer{}}, "N ptrStringer\n", "N\nptrStringer\n")
	testCase(t, "nil *value fmt.Stringer", struct{ N *valueStringer }{nil}, "\n", "N\n \n")
	testCase(t, "nil *pointer fmt.Stringer", struct{ N *ptrStringer }{nil}, "\n", "N\n \n")

	{
		type namedString string
		type namedInt int
		testCase(t, "named string", struct{ N namedString }{"foo"}, "N foo\n", "N\nfoo\n")
		testCase(t, "named int", struct{ N namedInt }{42}, "N 42\n", "N\n42\n")
	}

	{
		date := time.Date(2026, time.January, 01, 01, 01, 01, 01, time.Local)
		testCase(t, "time.Time", struct{ T time.Time }{date}, "T 2026-01-01 01:01:01\n", "T\n2026-01-01 01:01:01\n")
	}
	{
		date := time.Date(2026, time.January, 01, 01, 01, 01, 01, time.UTC)
		localStr := date.In(time.Local).Format(time.DateTime)
		testCase(t, "time.Time", struct{ T time.Time }{date}, fmt.Sprintf("T %v\n", localStr), fmt.Sprintf("T\n%v\n", localStr))
	}

	testCase(t, "control chars", struct {
		FooBarBaz string
		Str       string
	}{FooBarBaz: "FooBarBaz", Str: "bar\tfoo"},
		"FooBarBaz FooBarBaz\nStr       bar\tfoo\n",
		"FooBarBaz Str\nFooBarBaz bar\tfoo\n",
	)

	{
		type addr struct {
			Street string `text:"street"`
			ZIP    string `text:"zip"`
		}
		type person struct {
			Name string `text:"name"`
			Age  int
			Addr addr `text:",embed"`
		}
		testCase(t, "complex structure", person{
			Name: "Alice",
			Age:  30,
			Addr: addr{Street: "Main St", ZIP: "12345"},
		},
			cutFirstNewline(`
name   Alice
Age    30
street Main St
zip    12345
`),
			cutFirstNewline(`
name  Age street  zip
Alice 30  Main St 12345
`))
	}
}

func TestSlice(t *testing.T) {
	type row struct {
		Name string
		Age  int
	}
	vals := []row{
		{Name: "Alice", Age: 30},
		{Name: "Bob", Age: 25},
	}
	var got strings.Builder
	if err := MarshalSlice(&got, vals); err != nil {
		t.Fatal(err)
	}
	want := cutFirstNewline(`
Name  Age
Alice 30
Bob   25
`)
	if diff := cmp.Diff(want, got.String()); diff != "" {
		t.Errorf("MarshalSlice mismatch (-want +got):\n%s", diff)
	}
}

func TestPanics(t *testing.T) {
	mustPanic := func(t *testing.T, f func()) {
		t.Helper()
		defer func() {
			if recover() == nil {
				t.Error("expected panic but none occurred")
			}
		}()
		f()
	}

	t.Run("duplicated field names", func(t *testing.T) {
		mustPanic(t, func() {
			_ = MarshalElement(io.Discard, struct {
				Foo string `text:"name"`
				Bar string `text:"name"`
			}{})
		})
	})

	t.Run("duplicated field names with embed", func(t *testing.T) {
		mustPanic(t, func() {
			_ = MarshalElement(io.Discard, struct {
				Foo string
				Bar struct {
					Foo string
				} `text:",embed"`
			}{})
		})
	})

	t.Run("invalid type", func(t *testing.T) {
		mustPanic(t, func() {
			_ = MarshalElement(io.Discard, struct{ Foo []string }{})
		})
	})

	t.Run("non-embedded struct", func(t *testing.T) {
		mustPanic(t, func() {
			_ = MarshalElement(io.Discard, struct{ Inner struct{ Foo string } }{})
		})
	})
}
