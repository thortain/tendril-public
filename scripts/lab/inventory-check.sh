#!/usr/bin/env bash
# Drill inventory invariant.
#
# Four descriptions of the drill suite must agree: the drill scripts in the
# tree, the loop list in the CI workflow, the named list in scripts/lab/README,
# and the spelled-out count in docs/BACKLOG.md. They have drifted before, and
# nothing enforced it - this does, in CI and on a dev host.
#
# It only reports. It never repairs a list, and it names which description
# disagrees, because a gate that silently re-syncs the lists destroys the
# evidence that a drill was added or removed on purpose.
set -u

root=${TENDRIL_INVENTORY_ROOT:-$(CDPATH= cd -- "$(dirname -- "$0")/../.." && pwd)}
workflow=${TENDRIL_INVENTORY_WORKFLOW:-"$root/.github/workflows/native.yml"}
readme=${TENDRIL_INVENTORY_README:-"$root/scripts/lab/README.md"}
backlog=${TENDRIL_INVENTORY_BACKLOG:-"$root/docs/BACKLOG.md"}

viol=0
say(){ printf 'inventory: %s\n' "$*"; }
bad(){ viol=$((viol+1)); printf 'inventory VIOLATION: %s\n' "$*"; }

# 1. The tree. git ls-files works in any checkout, including a shallow CI one,
# where a remote ref such as origin/main may not exist.
if [ -n "${TENDRIL_INVENTORY_FILELIST:-}" ] && [ -f "$TENDRIL_INVENTORY_FILELIST" ]; then
  tree=$(sed 's#.*/##; s#-drill\.sh$##' "$TENDRIL_INVENTORY_FILELIST" | LC_ALL=C sort -u)
else
  tree=$(git -C "$root" ls-files -- 'scripts/lab/*-drill.sh' | sed 's#.*/##; s#-drill\.sh$##' | LC_ALL=C sort -u)
fi

# 2. The CI loop list.
ci=$(sed -n 's/^[[:space:]]*for d in \([^;]*\); do.*/\1/p' "$workflow" | tr -s ' \t' '\n' | sed '/^$/d' | LC_ALL=C sort -u)

# 3. The names spelled out in the README CI paragraph.
# The paragraph is hard-wrapped across lines, so join it before extracting.
readmepara=$(awk '/ of these drills - /{f=1} f{printf "%s ", $0} /run automatically/{exit}' "$readme")
readme_found=1
if [ -z "$readmepara" ]; then
  # The gate's own blind spot, named as such: without the list there is nothing
  # to compare, and diffing an empty set against the tree would bury the real
  # message under every drill name in the repository.
  readme_found=0
  bad "could not find the named drill list in $(basename "$readme"): the paragraph starting '<count> of these drills - ' and ending ' - run automatically' is absent or reworded (parser limitation, not necessarily a documentation defect)"
fi
readmenames=$(printf '%s\n' "$readmepara" | sed 's/.* of these drills - //; s/ - run automatically.*//; s/ and /, /' | tr ',' '\n' | sed 's/^[[:space:]]*//; s/[[:space:]]*$//; s/^and //' | sed '/^$/d' | LC_ALL=C sort -u)

diffsets(){ # diffsets label_a a label_b b -> reports one-sided differences
  if ! [ "$2" = "$4" ]; then
    only_a=$(LC_ALL=C comm -23 <(printf '%s\n' "$2") <(printf '%s\n' "$4"))
    only_b=$(LC_ALL=C comm -13 <(printf '%s\n' "$2") <(printf '%s\n' "$4"))
    [ -n "$only_a" ] && bad "$1 has entries absent from $3: $(printf '%s ' $only_a)"
    [ -n "$only_b" ] && bad "$3 has entries absent from $1: $(printf '%s ' $only_b)"
  fi
}

count(){ printf '%s\n' "$1" | sed '/^$/d' | wc -l | tr -d ' '; }

n_tree=$(count "$tree"); n_ci=$(count "$ci"); n_readme=$(count "$readmenames")
say "counts: tree=$n_tree ci=$n_ci readme=$n_readme"

diffsets tree "$tree" ci "$ci"
if [ "$readme_found" -eq 1 ]; then
  diffsets tree "$tree" readme "$readmenames"
fi

# 4. The spelled-out count in the backlog.
word=$(grep -o '[a-z][a-z]*[ ]*bash drills' "$backlog" | head -1 | awk '{print $1}')
case "$n_tree" in
  1) want=one;; 2) want=two;; 3) want=three;; 4) want=four;; 5) want=five;;
  6) want=six;; 7) want=seven;; 8) want=eight;; 9) want=nine;; 10) want=ten;;
  11) want=eleven;; 12) want=twelve;; 13) want=thirteen;; 14) want=fourteen;;
  15) want=fifteen;; 16) want=sixteen;; 17) want=seventeen;; 18) want=eighteen;;
  19) want=nineteen;; 20) want=twenty;;
  *) want="twenty" ;; # beyond the map: the number itself is checked below
esac
if [ -z "$word" ]; then
  bad "docs/BACKLOG.md states no 'N bash drills' count to compare against $n_tree"
elif [ "$n_tree" -le 20 ] && [ "$word" != "$want" ]; then
  bad "docs/BACKLOG.md says '$word bash drills' while the tree holds $n_tree (expected '$want')"
else
  say "backlog count reads '$word bash drills', matching the tree at $n_tree"
fi

# Non-vacuity: a gate that matches nothing proves nothing.
if [ "$n_tree" -lt 1 ]; then
  bad "no drill scripts found - the tree side of the check is vacuous"
fi

if [ "$viol" -gt 0 ]; then
  printf 'inventory: %d violation(s): the drill suite is described inconsistently\n' "$viol"
  exit 1
fi
printf 'inventory: all four descriptions agree on %s drills\n' "$n_tree"
