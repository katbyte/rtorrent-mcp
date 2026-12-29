void
initialize_command_file() {
  CMD2_FILE("f.path",            [](auto* file, auto) { return file->path()->as_string(); });
  CMD2_FILEITR("fi.is_file",     std::bind(&torrent::FileListIterator::is_file, std::placeholders::_1));

  CMD2_REDIRECT_FILE("f.path_old", "f.path");

  rpc::rpc.mark_safe("f.path");
  rpc::rpc.mark_safe("f.frozen_path.base64_as_binary");
}
