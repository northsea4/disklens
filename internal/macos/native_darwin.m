#import <Foundation/Foundation.h>
#include "native_darwin.h"
#include <string.h>
#include <stdlib.h>

int dl_trash_item(const char *path, char *err_buf, int err_buf_len) {
    @autoreleasepool {
        if (!path) {
            if (err_buf && err_buf_len > 0) {
                strncpy(err_buf, "null path", (size_t)err_buf_len - 1);
                err_buf[err_buf_len - 1] = '\0';
            }
            return -1;
        }
        NSString *nsPath = [NSString stringWithUTF8String:path];
        if (!nsPath) {
            if (err_buf && err_buf_len > 0) {
                strncpy(err_buf, "invalid UTF-8 path", (size_t)err_buf_len - 1);
                err_buf[err_buf_len - 1] = '\0';
            }
            return -1;
        }
        NSURL *url = [NSURL fileURLWithPath:nsPath];
        NSURL *resultingURL = nil;
        NSError *err = nil;
        BOOL ok = [[NSFileManager defaultManager] trashItemAtURL:url resultingItemURL:&resultingURL error:&err];
        if (!ok) {
            if (err_buf && err_buf_len > 0) {
                const char *msg = err ? [[err localizedDescription] UTF8String] : "trashItemAtURL failed";
                strncpy(err_buf, msg ? msg : "unknown error", (size_t)err_buf_len - 1);
                err_buf[err_buf_len - 1] = '\0';
            }
            return -1;
        }
        return 0;
    }
}

char *dl_display_name(const char *path) {
    @autoreleasepool {
        if (!path) return NULL;
        NSString *nsPath = [NSString stringWithUTF8String:path];
        if (!nsPath) return NULL;
        NSString *name = [[NSFileManager defaultManager] displayNameAtPath:nsPath];
        if (!name) return NULL;
        const char *utf8 = [name UTF8String];
        return utf8 ? strdup(utf8) : NULL;
    }
}

int dl_read_app_plist(const char *plist_path, char **out_bundle_id, char **out_display_name) {
    @autoreleasepool {
        if (out_bundle_id) *out_bundle_id = NULL;
        if (out_display_name) *out_display_name = NULL;
        if (!plist_path) return -1;
        NSString *nsPath = [NSString stringWithUTF8String:plist_path];
        if (!nsPath) return -1;
        NSDictionary *dict = [NSDictionary dictionaryWithContentsOfFile:nsPath];
        if (!dict) return -1;

        id bid = [dict objectForKey:@"CFBundleIdentifier"];
        if ([bid isKindOfClass:[NSString class]] && out_bundle_id) {
            const char *s = [(NSString *)bid UTF8String];
            if (s) *out_bundle_id = strdup(s);
        }
        id dname = [dict objectForKey:@"CFBundleDisplayName"];
        if (![dname isKindOfClass:[NSString class]]) {
            dname = [dict objectForKey:@"CFBundleName"];
        }
        if ([dname isKindOfClass:[NSString class]] && out_display_name) {
            const char *s = [(NSString *)dname UTF8String];
            if (s) *out_display_name = strdup(s);
        }
        return 0;
    }
}
