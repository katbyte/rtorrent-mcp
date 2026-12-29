/* commands that are written out of the file are none of rTorrent's:
  CMD2_TRACKER("t.commented_out", [](auto* tracker, auto) { return tracker->url(); });
*/
void
initialize_command_tracker() {
  // CMD2_TRACKER("t.line_comment", [](auto* tracker, auto) { return tracker->url(); });
  CMD2_TRACKER("t.url", [](auto* tracker, auto) { return tracker->url_or("http://tracker.example.net/announce"); });
}
