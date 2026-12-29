// the made-up download commands: one of each way a slot is written
#define CMD2_DL_VAR_VALUE(key, first_key, second_key)                   \
  CMD2_DL(key, std::bind(&download_get_variable, std::placeholders::_1, first_key, second_key)); \
  CMD2_DL_VALUE_P(key ".set", std::bind(&download_set_variable_value, \
                                             std::placeholders::_1, std::placeholders::_2, \
                                             first_key, second_key));

torrent::Object
apply_d_erase(core::Download* download, [[maybe_unused]] const torrent::Object& rawArgs) {
  return torrent::Object();
}

torrent::Object
apply_d_views_has(core::Download* download, const torrent::Object& rawArgs) {
  return torrent::Object();
}

void
initialize_command_download() {
  CMD2_DL         ("d.name",              [](auto* download, auto) { return download->info()->name(); });
  CMD2_DL         ("d.custom1",           [](auto* download, const auto&) { return download->custom1(); });
  CMD2_DL         ("d.views.has",         &apply_d_views_has);
  CMD2_DL         ("d.erase",             &apply_d_erase);
  CMD2_DL         ("d.size_bytes",        std::bind(&size_bytes, std::placeholders::_1));
  CMD2_DL         ("d.tracker.send_scrape", std::bind(&send_scrape, std::placeholders::_1, std::placeholders::_2));
  CMD2_DL_VALUE_V ("d.priority.set",      std::bind(&set_priority, std::placeholders::_1, std::placeholders::_2));
  CMD2_DL_STRING  ("d.custom",            [](auto* download, auto& key) { return download->custom(key); });
  CMD2_DL_LIST    ("f.multicall",         std::bind(&f_multicall, std::placeholders::_1, std::placeholders::_2));
  CMD2_DL_VAR_VALUE("d.mode", "rtorrent", "mode");

  CMD2_FUNC_SINGLE("d.start",             "d.open= ;d.resume=");

  CMD2_DL         ("d.delete_tied",       [](auto* download, auto) { return delete_tied(download); });

  rpc::rpc.mark_safe("d.name");
  rpc::rpc.mark_safe("d.size_bytes");
}
