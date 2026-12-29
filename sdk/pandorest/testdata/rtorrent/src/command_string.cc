void
initialize_command_string() {
  CMD2_ANY_LIST("string.len", std::bind(&apply_len, std::placeholders::_2));

  for (const auto name : {"string.len"})
    rpc::rpc.mark_safe(name);
}
