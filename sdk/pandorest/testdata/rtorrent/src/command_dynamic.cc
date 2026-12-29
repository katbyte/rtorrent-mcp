// method.insert's own work, which makes commands of the names it is given
void
system_method_insert_object(const std::string& raw_key) {
  CMD2_ANY(raw_key, std::bind(&get, raw_key));
  CMD2_ANY_VALUE(raw_key + ".set", std::bind(&set, raw_key, std::placeholders::_2));
  rpc::commands.create_redirect(new_key, dest_key, rpc::CommandMap::flag_public_rpc | rpc::CommandMap::flag_modifiable);
}

void
initialize_command_dynamic() {
  CMD2_VAR_VALUE   ("method.use_intermediate", 3);
  CMD2_ANY_LIST    ("method.insert", std::bind(&system_method_insert, std::placeholders::_2));
}
