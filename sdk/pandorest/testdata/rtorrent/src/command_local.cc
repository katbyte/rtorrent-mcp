torrent::Object
group_insert(const torrent::Object::list_type& args) {
  const std::string& name = check_name(post_increment(itr, last)->as_string());
  const std::string& view = check_name(post_increment(itr, last)->as_string());

  rpc::commands.call("method.insert", rpc::create_object_list("group." + name + ".ratio.enable", "simple",
                                                              "schedule=group." + name + ".ratio,5,60,on_ratio=" + name));
  rpc::commands.call("method.insert", rpc::create_object_list("group." + name + ".view", "string", view));
  rpc::commands.call("method.insert", rpc::create_object_list("group." + name + ".ratio.min", "value", (int64_t)200));
  rpc::commands.call("method.insert", rpc::create_object_list("group." + name + ".ratio.max", "value", (int64_t)300));
  rpc::commands.call("method.insert", rpc::create_object_list("group." + name + ".ratio.upload", "value", (int64_t)20 << 20));

  rpc::rpc.mark_safe("group." + name + ".view");
  rpc::rpc.mark_safe("group." + name + ".view.set");
  rpc::rpc.mark_safe("group." + name + ".ratio.min");
  rpc::rpc.mark_safe("group." + name + ".ratio.min.set");
  rpc::rpc.mark_safe("group." + name + ".ratio.max");
  rpc::rpc.mark_safe("group." + name + ".ratio.max.set");
  rpc::rpc.mark_safe("group." + name + ".ratio.upload");
  rpc::rpc.mark_safe("group." + name + ".ratio.upload.set");

  return name;
}

void
initialize_command_local() {
  CMD_ANY_LIST  ("group.insert", std::bind(&group_insert, std::placeholders::_2));

#ifdef HAVE_LUA
  CMD_ANY         ("lua.execute",                    std::bind(&rpc::execute_lua, lua_engine, std::placeholders::_1, std::placeholders::_2, 0));
#endif
}
