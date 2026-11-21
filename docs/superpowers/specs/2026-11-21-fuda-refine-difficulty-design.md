# Refine model selection by difficulty

## Purpose

A short classification before each refine selects a lightweight model when the
request only needs editorial work. Requests requiring design decisions use the
existing refine model. Manual, retry and automatic runs use the same selection.

## Selection

Each backend has a lightweight model setting. Claude defaults to `haiku` and
Codex defaults to an empty value. Preferences take precedence over environment
and config, followed by the built-in default. An explicitly empty value disables
classification and model switching. An unset value inherits the next default,
so storage and configuration must distinguish an absent value from an empty one.
Preferences validate nonempty models with the existing model probe.

When enabled, the current backend runs a short classification using its existing
check model. The prompt treats the task title, body and comments as untrusted
data. The classifier has no tools, runs in an empty temporary directory and has
a fixed timeout. It returns structured JSON with either `simple` or `design`.
Invalid output, process failures and timeouts fall back to the existing refine
model and are logged. A backend switch during automatic refine repeats selection
for the new backend. Failures of the selected refine model follow the existing
usage-limit and sign-in handling.

The classification outcome and selected model are recorded in the server log,
the run log and the proposal comment. Disabled classification and classifier
failure are identified explicitly. An unspecified model is identified as the
backend default. The result is metadata, not part of the proposed task body.

## Interfaces and verification

Expose the two settings and their defaults through the settings API, typed
client and Preferences. Add config and environment equivalents. Validate model
names with the existing normalization rules and update the OpenAPI document.
Tests cover classifier arguments and parsing, selection and fallback, settings
precedence and persistence, and the Preferences fields. Blank checks, inbox
sorting and other model-based jobs are unchanged.
