torrent::Object
apply_cat([[maybe_unused]] rpc::target_type target, const torrent::Object& rawArgs) {
  return torrent::Object();
}

torrent::Object
apply_false([[maybe_unused]] rpc::target_type target, [[maybe_unused]] const torrent::Object& rawArgs) {
  return (int64_t)0;
}

void
initialize_command_ui() {
  CMD2_ANY("cat",   &apply_cat);
  CMD2_ANY("false", &apply_false);
  CMD2_ANY("print", &apply_print_nowhere);

  // Build set/get methods for all color definitions
  for (int color_id = 1; color_id < display::RCOLOR_MAX; color_id++) {
    CMD2_ANY_STRING(std::string(display::color_vars[color_id]) + ".set", [color_id](const auto&, const auto& arg) {
      return apply_set_color(color_id, arg);
    });

    CMD2_ANY(display::color_vars[color_id], [color_id](const auto&, const auto&) {
      return control->object_storage()->get_str(display::color_vars[color_id]);
    });
  }
}
