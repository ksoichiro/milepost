package model

// MaxRefineInstructions caps a project's refine_instructions in bytes. Refine
// sends the text with every run.
const MaxRefineInstructions = 4000

// MaxLaunchTemplate caps a project's launch_template in bytes.
const MaxLaunchTemplate = 4000

// DefaultLaunchTemplate is the first prompt of Start agent and of automatic
// starts when neither the project nor the server sets a Launch template. The
// web UI reads it from the settings API, so this is its only definition.
const DefaultLaunchTemplate = "Work on {id}. Reply in {language}."
