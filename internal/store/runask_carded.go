// The head of a stale-pack refusal: which build and where a pack was read when
// its ask was carded, against the build and the place it is read now.
package store

import (
	"fmt"
	"strings"
)

// CardedUnder is the head of a stale-build refusal: the build the ask was
// carded under and the one the yard runs now. A card written before cards
// kept the build names none: it was carded under an older yardr, and its
// refusal says to decline it and ask again, so old cards drain.
func CardedUnder(seq uint64, wasBuild, nowBuild string) string {
	return fmt.Sprintf("ask %d was carded under %s and this yard now runs %s", seq, buildWords(wasBuild), buildWords(nowBuild))
}

// buildWords names a build in a stale-build refusal: "yardr <build>", or
// "an older yardr" where the card kept none. The build is carried
// structurally, never trimmed out of the label that holds it beside its
// provenance.
func buildWords(build string) string {
	if build == "" {
		return "an older yardr"
	}
	return "yardr " + build
}

// LabelWithoutBuild is a pack's label with its build left out: "embedded in
// yardr", whichever build embeds it. An approval is held to the pack's bytes
// and to who embeds them; the build is provenance, which the card keeps in
// Seen and the head of a refusal names (CardedUnder), and a build that moved
// under the same bytes changes nothing the approval runs. A card that kept
// no build has none to leave out, so its label stands whole and differs from
// every label that is stripped: it was carded by an older yardr, and it
// drains.
func LabelWithoutBuild(label, build string) string {
	if build == "" {
		return label
	}
	return strings.TrimSpace(strings.TrimSuffix(label, build))
}

// CardedAt is the head of a stale-pack refusal. A label that ends with its
// build is a pack embedded in that build, and what moved is the build, so
// CardedUnder's words stand (a card that kept no build, an older yardr's, is
// read so too). Any other label is the place the pack was applied from, with
// the commit it stood at: where the labels differ once the builds are left
// out, the words name where the ask was carded from and where the connector
// is read from now, which for a directory is the directory at both commits.
func CardedAt(seq uint64, wasLabel, nowLabel, wasBuild, nowBuild string) string {
	if strings.HasSuffix(wasLabel, wasBuild) || LabelWithoutBuild(wasLabel, wasBuild) == LabelWithoutBuild(nowLabel, nowBuild) {
		return CardedUnder(seq, wasBuild, nowBuild)
	}
	return fmt.Sprintf("ask %d was carded from %s and the connector is now read from %s", seq, wasLabel, nowLabel)
}
