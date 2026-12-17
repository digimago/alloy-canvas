package core

import (
	"strings"
	"testing"
)

// The verdicts of Alloy v1.22.1 itself: each rule was run with `alloy run`
// (in loki.relabel); ok means the component started, otherwise Alloy refused
// it. The app must flag exactly the ones Alloy refuses.
func TestRelabelRulesMatchAlloy(t *testing.T) {
	cases := []struct {
		name  string
		lines []string
		ok    bool
	}{
		{"empty", []string{}, false},
		{"drop", []string{"action = \"drop\""}, true},
		{"keep_src", []string{"action = \"keep\"", "source_labels = [\"job\"]", "regex = \"a.*\""}, true},
		{"replace_tl", []string{"target_label = \"x\""}, true},
		{"replace_dollar_ok", []string{"target_label = \"x_${1}\"", "source_labels = [\"a\"]"}, true},
		{"replace_dollar_bad", []string{"target_label = \"$-x\""}, false},
		{"replace_utf8", []string{"target_label = \"my label\""}, true},
		{"hashmod_none", []string{"action = \"hashmod\"", "target_label = \"x\""}, false},
		{"hashmod_zero", []string{"action = \"hashmod\"", "target_label = \"x\"", "modulus = 0"}, false},
		{"hashmod_ok", []string{"action = \"hashmod\"", "target_label = \"x\"", "modulus = 4", "source_labels = [\"a\"]"}, true},
		{"hashmod_notl", []string{"action = \"hashmod\"", "modulus = 4"}, false},
		{"labelmap_ok", []string{"action = \"labelmap\"", "regex = \"__meta_(.+)\""}, true},
		{"labelmap_bad", []string{"action = \"labelmap\"", "replacement = \"a-b\""}, false},
		{"labeldrop_ok", []string{"action = \"labeldrop\"", "regex = \"tmp_.*\""}, true},
		{"labeldrop_src", []string{"action = \"labeldrop\"", "source_labels = [\"a\"]"}, false},
		{"labeldrop_emptysrc", []string{"action = \"labeldrop\"", "source_labels = []"}, false},
		{"labeldrop_sep", []string{"action = \"labeldrop\"", "separator = \";\""}, true},
		{"labelkeep_tl", []string{"action = \"labelkeep\"", "target_label = \"x\"", "replacement = \"y\""}, false},
		{"lower_ok", []string{"action = \"lowercase\"", "source_labels = [\"a\"]", "target_label = \"b\""}, true},
		{"lower_notl", []string{"action = \"lowercase\"", "source_labels = [\"a\"]"}, false},
		{"lower_repl", []string{"action = \"lowercase\"", "target_label = \"b\"", "replacement = \"z\""}, false},
		{"lower_repl_default", []string{"action = \"lowercase\"", "target_label = \"b\"", "replacement = \"$1\""}, true},
		{"keepequal_ok", []string{"action = \"keepequal\"", "source_labels = [\"a\"]", "target_label = \"b\""}, true},
		{"keepequal_regex", []string{"action = \"keepequal\"", "target_label = \"b\"", "regex = \"x\""}, false},
		{"keepequal_regex_default", []string{"action = \"keepequal\"", "target_label = \"b\"", "regex = \"(.*)\""}, true},
		{"dropequal_sep", []string{"action = \"dropequal\"", "target_label = \"b\"", "separator = \",\""}, false},
		{"empty_action", []string{"action = \"\""}, false},
	}
	for _, c := range cases {
		src := "loki.relabel \"r\" {\n\tforward_to = []\n\n\trule {\n\t\t" + strings.Join(c.lines, "\n\t\t") + "\n\t}\n}\n"
		m := Analyze(map[string][]byte{"a.alloy": []byte(src)}, []string{"a.alloy"}, "a.alloy")
		var got []string
		for _, p := range m.Problems {
			if p.Code == ProblemRelabelRule {
				got = append(got, p.Message)
			}
		}
		if c.ok && len(got) > 0 {
			t.Errorf("%s: Alloy accepts it, the app says %q", c.name, got)
		}
		if !c.ok && len(got) == 0 {
			t.Errorf("%s: Alloy refuses it, the app says nothing", c.name)
		}
	}
}

// Rules nested deeper are checked too, and values Alloy computes are left alone.
func TestRelabelRulesNestedAndComputed(t *testing.T) {
	src := `prometheus.remote_write "w" {
	endpoint {
		url = "http://x"

		write_relabel_config {
			action = "hashmod"
		}
	}
}

loki.relabel "r" {
	forward_to = []

	rule {
		action = sys.env("ACTION")
	}

	rule {
		action       = "replace"
		target_label = sys.env("T")
	}
}
`
	m := Analyze(map[string][]byte{"a.alloy": []byte(src)}, []string{"a.alloy"}, "a.alloy")
	var got []string
	for _, p := range m.Problems {
		if p.Code == ProblemRelabelRule {
			got = append(got, p.Node+": "+p.Message)
		}
	}
	if len(got) != 2 || !strings.Contains(got[0], "remote_write.w: hashmod needs modulus") || !strings.Contains(got[1], "hashmod needs target_label") {
		t.Errorf("got %q", got)
	}
}
