package tools

// answerLength is the most of any one piece of text an answer carries: what came from rTorrent is cleaned of what does not show and cut to this.
const answerLength = 16 << 10

// handles are the answer fields, by JSON name, that a later call hands back or a person types in: a download's hash, a path, a label. They go back
// exactly as they came, so the registry leaves them uncleaned.
var handles = []string{"hash", "path", "directory", "label", "views", "url", "id", "throttle", "value"}

// serverSaid are the answer fields that carry rTorrent's own words, or a tracker's: what went wrong, and an audit's finding that quotes it. Such
// words can quote an address with a key in it, which was never the caller's to see, so an address under one of these names loses its sign-in, its
// query and what follows a #.
var serverSaid = []string{"message", "detail"}
