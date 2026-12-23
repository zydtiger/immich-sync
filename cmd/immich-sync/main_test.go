package main

import (
	"flag"
	"reflect"
	"testing"
)

func TestPermuteFlags(t *testing.T) {
	fs := flag.NewFlagSet("test", flag.ContinueOnError)
	fs.String("out", "", "")
	fs.Bool("json", false, "")

	cases := []struct {
		name string
		args []string
		want []string
	}{
		{
			name: "flags after positional",
			args: []string{"pos1", "--out", "/tmp/x", "--json"},
			want: []string{"--out", "/tmp/x", "--json", "--", "pos1"},
		},
		{
			name: "only flags no separator",
			args: []string{"--out", "/tmp/x", "--json"},
			want: []string{"--out", "/tmp/x", "--json"},
		},
		{
			name: "trailing bare double dash",
			args: []string{"--json", "--"},
			want: []string{"--json"},
		},
		{
			name: "flag-like positional after double dash",
			args: []string{"--out", "/tmp/x", "--", "--not-a-flag"},
			want: []string{"--out", "/tmp/x", "--", "--not-a-flag"},
		},
		{
			name: "positional before and after double dash",
			args: []string{"pos1", "--json", "--", "--not-a-flag", "pos2"},
			want: []string{"--json", "--", "pos1", "--not-a-flag", "pos2"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := permuteFlags(fs, tc.args)
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("permuteFlags(%v) = %v, want %v", tc.args, got, tc.want)
			}
		})
	}
}

func TestParseFlagsDoubleDash(t *testing.T) {
	t.Run("trailing bare double dash accepted", func(t *testing.T) {
		fs := flag.NewFlagSet("preflight", flag.ContinueOnError)
		bindCommonFlags(fs)
		handled, code := parseFlags(fs, []string{"--json", "--"}, "usage")
		if handled || code != 0 {
			t.Fatalf("expected handled=false code=0, got handled=%v code=%d", handled, code)
		}
	})

	t.Run("flag-like arg after double dash treated as positional", func(t *testing.T) {
		fs := flag.NewFlagSet("preflight", flag.ContinueOnError)
		bindCommonFlags(fs)
		if err := fs.Parse(permuteFlags(fs, []string{"pos1", "--json", "--", "--not-a-flag"})); err != nil {
			t.Fatalf("unexpected parse error: %v", err)
		}
		wantPos := []string{"pos1", "--not-a-flag"}
		if !reflect.DeepEqual(fs.Args(), wantPos) {
			t.Fatalf("fs.Args() = %v, want %v", fs.Args(), wantPos)
		}
	})
}

func TestParseFlagsRejectsUnexpectedPositional(t *testing.T) {
	fs := flag.NewFlagSet("preflight", flag.ContinueOnError)
	bindCommonFlags(fs)
	handled, code := parseFlags(fs, []string{"extra"}, "usage")
	if !handled || code != 2 {
		t.Fatalf("expected handled=true code=2, got handled=%v code=%d", handled, code)
	}
}
