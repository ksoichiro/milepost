package agent

import "math/rand/v2"

// Branch names are "<adjective>-<animal>". They carry no task ID (main
// design 4.12): a branch reaches the remote, in pushes, pull requests and
// merge commit messages. The worktree directory is named after the task
// instead (Worktrees.Create), as it stays on this machine.
var adjectives = []string{
	"agile", "amber", "brave", "bright", "calm", "clever", "cosmic", "crisp", "curious", "daring",
	"eager", "fancy", "fierce", "gentle", "giant", "golden", "happy", "humble", "jolly", "keen",
	"kind", "lively", "lucky", "mellow", "mighty", "nimble", "noble", "orange", "patient", "playful",
	"polite", "proud", "quick", "quiet", "rapid", "rustic", "shiny", "silent", "silver", "smooth",
	"snowy", "steady", "sunny", "swift", "tidy", "vivid", "warm", "wild", "wise", "zesty",
}

var animals = []string{
	"badger", "beaver", "bison", "buffalo", "camel", "cheetah", "cobra", "condor", "coyote", "crane",
	"dolphin", "eagle", "falcon", "ferret", "fox", "gecko", "giraffe", "heron", "hippo", "ibis",
	"jackal", "jaguar", "koala", "lemur", "lion", "llama", "lynx", "marmot", "meerkat", "moose",
	"narwhal", "newt", "ocelot", "orca", "otter", "owl", "panda", "parrot", "pelican", "penguin",
	"puffin", "rabbit", "raven", "salmon", "seal", "tiger", "turtle", "walrus", "weasel", "wolf",
}

// randomName returns a new "<adjective>-<animal>" name.
func randomName() string {
	return adjectives[rand.IntN(len(adjectives))] + "-" + animals[rand.IntN(len(animals))]
}
