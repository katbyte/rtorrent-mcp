int
main(int argc, char** argv) {
  rpc::parse_command_multiple
    (rpc::make_target(),
     "method.insert = event.download.finished,multi|rlookup|static\n"
     "method.insert = view.hidden_count,value|private\n"
     "method.insert.c_simple = group.insert_persistent_view,"
     "view.add=$argument.0=\n"
     "group.insert = seeding,seeding\n"
     "method.set_key = event.download.finished, 1_log, ((print,done))\n"
    );

  CMD2_REDIRECT        ("ratio.min", "group.seeding.ratio.min");
  CMD_REDIRECT_NO_EXPORT("scgi_port", "network.scgi.open_port");

  if (rpc::call_command_value("method.use_deprecated") == 1) {
    CMD2_REDIRECT        ("network.port_range", "network.listen.port.range");
    CMD2_ANY             ("execute2", std::bind(&execute, std::placeholders::_2));
  }

  return 0;
}
