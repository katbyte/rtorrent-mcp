void
initialize_command_peer() {
  CMD2_PEER("p.address", [](auto* peer, auto) { return peer->address(); });
}
