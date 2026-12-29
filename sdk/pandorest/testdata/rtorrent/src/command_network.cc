void
initialize_command_network() {
  CMD2_ANY_VALUE_KB("throttle.global_up.max_rate.set_kb", std::bind(&set_up_rate, std::placeholders::_2));
  CMD2_ANY_STRING("network.scgi.open_port", std::bind(&open_port, std::placeholders::_2));
  CMD2_ANY("network.listen.port.range", std::bind(&port_range));
#ifdef HAVE_SYSTEMD
  CMD2_ANY("network.scgi.open_systemd_only", std::bind(&apply_scgi_systemd));
#endif
#ifdef HAVE_XMLRPC_TINYXML2
  CMD2_ANY("system.listMethods", std::bind(&system_listMethods));
#else
  CMD2_ANY("system.listMethods.never", std::bind(&system_listMethods));
#endif
}
