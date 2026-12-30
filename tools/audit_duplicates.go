package tools

import (
	"cmp"
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// audit_duplicates goes by names alone. A release is named for what it is, then when it is from, then how it was made: "The.Film.2019.1080p.WEB",
// "A.Show.S04E13.720p.HDTV-GROUP". What comes before the year, the episode or the first word about how it was made is taken for the title, so two
// releases of one film or episode come out the same. It is a guess, and says so.

var (
	// episodeWord is an episode or a season as a release writes one: S04E13, S04E13E14, 4x13, S04
	episodeWord = regexp.MustCompile(`^(s\d{1,2}(e\d{1,3})*|\d{1,2}x\d{2,3})$`)
	yearWord    = regexp.MustCompile(`^(19|20)\d{2}$`)
	// madeWord is a word about how a release was made, which a title ends before: only words no title is likely to hold
	madeWord = regexp.MustCompile(`^(\d{3,4}[pi]|uhd|hdtv|pdtv|sdtv|bluray|bdrip|brrip|bdremux|remux|webrip|webdl|dvdrip|dvdscr|hdrip|xvid|divx|x264|x265|h264|h265|hevc)$`)
	// notWord is what stands between the words of a release's name
	notWord = regexp.MustCompile(`[^\p{L}\p{N}']+`)
	// fileEnding is what a one-file download's name ends in, and a magnet link's name as rTorrent writes one
	fileEnding = regexp.MustCompile(`(?i)\.(mkv|mp4|m4v|avi|mov|wmv|mpg|mpeg|iso|img|bin|zip|rar|7z|tar|gz|mp3|flac|m4a|m4b|epub|pdf|meta)$`)
)

// titleOf is what a download is of, as far as its name says: the words of its title, and its year or episode where the name has one. Two releases
// of one thing answer the same. A name with no title before those answers "".
func titleOf(name string) string {
	words := strings.Fields(notWord.ReplaceAllString(strings.ToLower(fileEnding.ReplaceAllString(name, "")), " "))
	for i, w := range words {
		w = strings.ReplaceAll(w, "'", "")
		words[i] = w
		if i == 0 {
			continue
		}

		switch {
		case episodeWord.MatchString(w), yearWord.MatchString(w):
			return strings.Join(words[:i+1], " ")
		case madeWord.MatchString(w):
			return strings.Join(words[:i], " ")
		}
	}

	return strings.Join(words, " ")
}

// duplicateAudit finds downloads that look to be of one thing, by their names: two releases of a film or an episode. Two of one name and size, as a
// cross-seed keeps them, are one copy and are left.
func (r *registry) duplicateAudit(ctx context.Context) (*findings, error) {
	all, unnamed, err := r.auditedNamed(ctx)
	if err != nil {
		return nil, err
	}

	f := &findings{checked: len(all), note: unnamed}
	of := map[string][]audited{}
	for _, d := range all {
		if title := titleOf(d.name); title != "" {
			of[title] = append(of[title], d)
		}
	}

	for title, same := range of {
		if !slices.ContainsFunc(same, func(d audited) bool { return d.name != same[0].name || d.size != same[0].size }) {
			continue
		}

		// the one to keep: the furthest along, then one with a peer that has all of it, then the largest
		slices.SortFunc(same, func(a, b audited) int {
			return cmp.Or(cmp.Compare(percent(b.done, b.size), percent(a.done, a.size)), cmp.Compare(min(b.seeders, 1), min(a.seeders, 1)), cmp.Compare(b.size, a.size), cmp.Compare(a.hash, b.hash))
		})
		best := same[0]
		for _, d := range same {
			advice := fmt.Sprintf("%s (%s) is the furthest along, at %d%%, so once that one is here download_remove takes this one away", best.name, best.hash, percent(best.done, best.size))
			if d.hash == best.hash {
				advice = fmt.Sprintf("this one is the furthest along, at %d%%, so it is the one to keep", percent(d.done, d.size))
			}
			f.add(notice, "same_title", d.hash, d.name, "%s looks to be one of %d downloads of %q, going by their names: %s", d.name, len(same), title, advice)
		}
	}

	return f, nil
}
