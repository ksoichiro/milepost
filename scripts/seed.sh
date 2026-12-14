#!/usr/bin/env bash
# Seed a fresh milepost server with demo data for screenshots and the e2e flows.
#
# Usage: scripts/seed.sh [MILEPOST_URL]   (default http://127.0.0.1:3832)
#
# The web UI remembers the last project in localStorage and a fresh browser
# lands on the first project by prefix order. MOD sorts before TOYS, so a
# fresh browser opens on MOD; the e2e flows rely on that.
#
# Talks to the server over HTTP only (CLI and curl), never to SQLite.
# Refuses to run when the server already has projects.
set -euo pipefail

cd "$(dirname "$0")/.."
URL="${1:-${MILEPOST_URL:-http://127.0.0.1:3832}}"
export MILEPOST_URL="$URL"
MILEPOST="./bin/milepost"

if [ ! -x "$MILEPOST" ]; then
  echo "seed: $MILEPOST not found, run 'make build' first" >&2
  exit 1
fi

existing="$(MILEPOST_ACTOR=seed "$MILEPOST" project list --json)"
if [ "$existing" != "[]" ] && [ "$existing" != "null" ] && [ -n "$existing" ]; then
  echo "seed: $URL already has projects, refusing to seed a non-empty server" >&2
  exit 1
fi

export MILEPOST_ACTOR=seed

# mk PREFIX TITLE [task create flags...] prints the new task ID.
mk() {
  local prefix="$1" title="$2"
  shift 2
  "$MILEPOST" task create -p "$prefix" "$title" "$@" | awk 'NR==1 {print $2}'
}

"$MILEPOST" project create MOD --name Emberdeep --description "A demo adventure game mod" >/dev/null
"$MILEPOST" project create TOYS --name ToyBox >/dev/null
# Agent sessions need a repository to branch from (previews and e2e set this).
if [ -n "${DEMO_REPO_PATH:-}" ]; then
  "$MILEPOST" project update MOD --repo-path "$DEMO_REPO_PATH" >/dev/null
fi

auth=()
if [ -n "${MILEPOST_TOKEN:-}" ]; then auth=(-H "Authorization: Bearer $MILEPOST_TOKEN"); fi
curl -sf -X POST "$URL/api/v1/projects/MOD/task-types" \
  -H 'Content-Type: application/json' -H 'X-Milepost-Actor: seed' \
  ${auth[@]+"${auth[@]}"} -d '{"name":"Bug"}' >/dev/null

"$MILEPOST" milestone create -p MOD v0.3 --date 2026-11-15 --description "Boss rework" >/dev/null
"$MILEPOST" milestone create -p MOD v0.4 >/dev/null

short="Needs a closer look before the next release."
medium=$'Players report this in the second dungeon.\n\n- Reproduce on a fresh world\n- Check the loot table\n- Compare with the previous build\n\nNo crash log yet.'
long=$'## Background\n\nThis came up while playtesting the boss arena. The behavior differs between singleplayer and a dedicated server, which points at client-only state leaking into the tick handler.\n\n## Findings\n\n1. The arena trigger fires twice when two players enter within the same tick.\n2. The second trigger resets the phase counter, so the boss restarts its intro.\n3. The loot roll happens on the first trigger only, which hides the problem in most runs.\n\n## Proposal\n\nMove the phase state into the arena entity and guard the trigger with a per-tick latch. Add a regression test that enters with two players in one tick.'

# In Progress and Todo work, mixed priorities and body sizes.
mk MOD "Rework the boss arena trigger" --status "In Progress" --priority P0 --body "$long" >/dev/null
mk MOD "Fix duplicate loot in the second dungeon" --status "In Progress" --priority P1 --type Bug --body "$medium" >/dev/null
mk MOD "Add the dawn crystal recipe" --status Todo --priority P1 --milestone v0.3 --body "$short" >/dev/null
mk MOD "Tune mob spawn rates in the ruins" --status Todo --priority P2 --milestone v0.3 >/dev/null
mk MOD "Crash when opening the map near the portal" --status Todo --priority P0 --type Bug --body "$medium" >/dev/null
mk MOD "Localize item tooltips" --status Todo --priority P3 --body "$short" >/dev/null
mk MOD "Portal frame flickers on shaders" --status Todo --priority P2 --type Bug >/dev/null
mk MOD "Document the datapack format" --status Todo --priority P2 --milestone v0.4 --body "$long" >/dev/null
mk MOD "Add a config screen for difficulty" --status Todo --priority P1 --milestone v0.4 >/dev/null
mk MOD "Sound effects for the dawn bell" --status Todo --priority P3 --body "$short" >/dev/null

# Backlog, mostly unprioritized.
for i in "Evaluate a ranged weapon line" "Villager trades for dawn items" "Biome color pass" \
  "Particle effects for the portal" "Advancement tree layout" "Compatibility with other mods" \
  "Gamepad support for the journal" "Boss music loop" "Fog distance tuning" "Structure spacing audit"; do
  mk MOD "$i" >/dev/null
done
mk MOD "Creative tab icon" --priority P3 --body "$short" >/dev/null
mk MOD "Rare drop table review" --priority P2 --body "$medium" >/dev/null

# Parent and child pairs. Ids are captured because the children refer to them.
p1="$(mk MOD "Dungeon generation overhaul" --status "In Progress" --priority P1 --milestone v0.3 --body "$long")"
mk MOD "Room templates for the second dungeon" --status Todo --priority P1 --parent "$p1" >/dev/null
mk MOD "Corridor connectivity check" --status Todo --priority P2 --parent "$p1" --body "$short" >/dev/null
p2="$(mk MOD "Release checklist" --status Todo --priority P2 --milestone v0.4)"
mk MOD "Write the changelog" --status Todo --parent "$p2" >/dev/null

# Finished work.
d1="$(mk MOD "Set up the Gradle multi-version build" --status Done --priority P1)"
mk MOD "Initial dimension registration" --status Done --priority P0 --body "$medium" >/dev/null
mk MOD "Drop the old portal texture" --status Canceled --priority P3 >/dev/null
mk MOD "Support the legacy loader" --status Canceled --priority P2 --body "$short" >/dev/null

# One relation and three comments from an agent.
rel="$(mk MOD "Datapack loading order" --status Todo --priority P2)"
"$MILEPOST" link add "$rel" "$d1" >/dev/null
MILEPOST_ACTOR=claude-code "$MILEPOST" comment add "$p1" -m "Started on the room templates, see the child tasks." >/dev/null
MILEPOST_ACTOR=claude-code "$MILEPOST" comment add "$p1" -m "Merged the corridor check in commit 1f2e3d4." >/dev/null
MILEPOST_ACTOR=claude-code "$MILEPOST" comment add "$rel" -m "Related to the Gradle build, the pack format differs per version." >/dev/null

# A few tasks in the second project.
mk TOYS "Stacking blocks demo" --status "In Progress" --priority P1 >/dev/null
mk TOYS "Paint the wooden train" --status Todo --priority P2 --body "$short" >/dev/null
mk TOYS "Inventory of marbles" >/dev/null
mk TOYS "Retire the squeaky duck" --status Done >/dev/null

echo "seeded $URL: $("$MILEPOST" task list -p MOD --all | grep -c 'MOD-') MOD tasks"
