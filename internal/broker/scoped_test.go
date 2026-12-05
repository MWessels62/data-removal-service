package broker

import "testing"

func TestScopedTo(t *testing.T) {
	za := Broker{Countries: []string{"ZA"}}
	for _, c := range []struct {
		b       Broker
		country string
		want    bool
	}{
		{za, "ZA", true},
		{za, "za", true},
		{za, "South Africa", true}, // a legacy country name still resolves
		{Broker{Countries: []string{"NA", " ZA "}}, "ZA", true},
		{za, "DE", false},
		{za, "", false},         // no country: nothing is scoped to it
		{Broker{}, "ZA", false}, // no list: applies to everyone, but scoped to nobody
		{za, "Atlantis", false}, // unrecognised country
	} {
		if got := c.b.ScopedTo(c.country); got != c.want {
			t.Errorf("%v.ScopedTo(%q) = %v, want %v", c.b.Countries, c.country, got, c.want)
		}
	}
}
