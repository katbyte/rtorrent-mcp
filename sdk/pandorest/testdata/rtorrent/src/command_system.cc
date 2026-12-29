void
initialize_command_system() {
  CMD_ANY         ("system.client_version",           [](auto, auto)        { return std::string(PACKAGE_VERSION); });
  CMD_REDIRECT_NO_EXPORT("system.shutdown", "system.shutdown.normal");
  CMD_ANY         ("system.shutdown.normal",          [](auto, auto)        { return shutdown(); });

  for (uint32_t i = 0; i < torrent::runtime::SocketManager::category_count; ++i) {
    auto category      = static_cast<torrent::runtime::socket_manager_category_t>(i);
    auto category_name = "system.sockets." + torrent::option_to_str_or_throw(torrent::OPTION_SOCKET_CATEGORY, i);

    CMD_ANY        (category_name + ".size",      [category](auto, auto) { return size(category); });

    if (i == 0) {
      CMD_ANY      (category_name + ".min_alloc", [](auto, auto) { return generic_min(); });
      continue;
    }

    CMD_ANY_VALUE_V(category_name + ".max_alloc.set",   [category](auto, auto& value) { set_max(category, value); });
  }

  rpc::rpc.mark_safe("system.client_version");

  for (uint32_t i = 0; i < torrent::runtime::SocketManager::category_count; ++i) {
    auto category_name = "system.sockets." + torrent::option_to_str_or_throw(torrent::OPTION_SOCKET_CATEGORY, i);

    rpc::rpc.mark_safe(category_name + ".size");

    if (i == 0) {
      rpc::rpc.mark_safe(category_name + ".min_alloc");
      continue;
    }
  }
}
