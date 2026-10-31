package agent

import "math/rand/v2"

// Worktree and branch names are "<adjective>-<animal>", as Paseo's are. They
// carry no task ID (main design 4.12) and no digits, so a name is also a
// valid preview host label.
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
