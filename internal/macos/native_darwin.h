#ifndef DISKLENS_MACOS_NATIVE_H
#define DISKLENS_MACOS_NATIVE_H

// Moves path to macOS Trash using NSFileManager trashItemAtURL.
// Returns 0 on success; on failure writes error message into err_buf.
int dl_trash_item(const char *path, char *err_buf, int err_buf_len);

// Returns Finder localized display name for path (caller must free).
char *dl_display_name(const char *path);

// Reads CFBundleIdentifier and display name from an Info.plist (caller frees out strings).
// Returns 0 on success, non-zero if unreadable.
int dl_read_app_plist(const char *plist_path, char **out_bundle_id, char **out_display_name);

#endif
