package main

import "testing"

// TestHelpListsEveryCommandOnce: the grouped help names each command once,
// so a new command can't be left out of it.
func TestHelpListsEveryCommandOnce(t *testing.T) {
	seen := map[string]int{}
	for _, g := range groups {
		for _, n := range g.names {
			seen[n]++
		}
	}
	for n := range commands {
		if seen[n] != 1 {
			t.Errorf("%s is in the help %d times, want 1", n, seen[n])
		}
	}
	for n := range seen {
		if _, ok := commands[n]; !ok && n != "version" {
			t.Errorf("the help lists %s, which isn't a command", n)
		}
	}
}
