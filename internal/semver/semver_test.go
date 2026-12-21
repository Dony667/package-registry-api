package semver

import "testing"

func TestParse(t *testing.T) {
	for _, ok := range []string{"1.0.0", "0.12.3", "2.0.0-beta.1"} {
		if _, err := Parse(ok); err != nil {
			t.Errorf("%s должна быть корректной: %v", ok, err)
		}
	}
	for _, bad := range []string{"", "abc", "1.0", "1.0.0.0", "v1.0.0", "1.a.0"} {
		if _, err := Parse(bad); err == nil {
			t.Errorf("%q должна быть отклонена", bad)
		}
	}
}

func TestCompare(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{{"1.0.0", "1.0.0", 0}, {"1.2.0", "1.10.0", -1}, {"2.0.0", "1.9.9", 1}, {"1.0.0-beta", "1.0.0", -1}}
	for _, c := range cases {
		a, _ := Parse(c.a)
		b, _ := Parse(c.b)
		if got := a.Compare(b); got != c.want {
			t.Errorf("Compare(%s,%s)=%d, ожидалось %d", c.a, c.b, got, c.want)
		}
	}
}

func TestConstraint(t *testing.T) {
	cases := []struct {
		rng, ver string
		want     bool
	}{
		{"*", "9.9.9", true}, {"", "1.0.0", true}, {"1.2.3", "1.2.3", true}, {"1.2.3", "1.2.4", false},
		{">=1.0.0", "1.5.0", true}, {">=1.0.0", "0.9.0", false}, {"<2.0.0", "1.9.9", true},
		{"^1.2.0", "1.9.0", true}, {"^1.2.0", "2.0.0", false}, {"~1.2.0", "1.2.9", true}, {"~1.2.0", "1.3.0", false},
	}
	for _, c := range cases {
		cons, err := ParseConstraint(c.rng)
		if err != nil {
			t.Fatalf("%q: %v", c.rng, err)
		}
		v, _ := Parse(c.ver)
		if got := cons.Match(v); got != c.want {
			t.Errorf("%q против %s: %v, ожидалось %v", c.rng, c.ver, got, c.want)
		}
	}
	if _, err := ParseConstraint(">=abc"); err == nil {
		t.Error("некорректный диапазон должен быть отклонён")
	}
}
