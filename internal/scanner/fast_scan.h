#ifndef DISKLENS_FAST_SCAN_H
#define DISKLENS_FAST_SCAN_H

#include <stdint.h>

// Scans root_path using macOS getattrlistbulk() + pthreads without crossing
// filesystem mountpoints, deduplicating hardlinks, and writes structured JSON
// to out_json_path. Fully re-entrant with zero mutable global state.
// Returns 0 on success, non-zero on error.
int dl_fast_scan(
    const char *root_path,
    const char *out_json_path,
    uint64_t min_dir_bytes,
    uint64_t min_file_bytes,
    const char *strip_prefix,
    int nthreads,
    const char **excludes,
    int exclude_cnt
);

#endif
