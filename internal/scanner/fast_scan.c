#define _DARWIN_C_SOURCE
#include "fast_scan.h"

#include <errno.h>
#include <fcntl.h>
#include <inttypes.h>
#include <pthread.h>
#include <stdbool.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/attr.h>
#include <sys/stat.h>
#include <sys/time.h>
#include <sys/vnode.h>
#include <unistd.h>

#define INODE_SHARDS 64
#define INIT_BUCKETS 1024

typedef struct {
    uint64_t dev;
    uint64_t ino;
} InodeKey;

typedef struct {
    pthread_mutex_t mu;
    InodeKey *keys;
    uint8_t *used;
    size_t cap;
    size_t len;
} InodeShard;

typedef struct DirNode {
    char *path;
    struct DirNode *parent;
    uint64_t self_phys;
    uint64_t self_app;
    uint64_t self_files;
    uint64_t total_phys;
    uint64_t total_app;
    uint64_t total_files;
    int64_t mtime;
    int depth;
    struct DirNode **children;
    size_t child_len;
    size_t child_cap;
    pthread_mutex_t mu;
} DirNode;

typedef struct {
    char *path;
    uint64_t phys;
    uint64_t app;
    int64_t mtime;
} LargeFile;

typedef struct {
    DirNode **items;
    size_t head;
    size_t tail;
    size_t cap;
    size_t count;
    int active_workers;
    bool done;
    pthread_mutex_t mu;
    pthread_cond_t cv;
} WorkQueue;

typedef struct {
    InodeShard inodes[INODE_SHARDS];
    WorkQueue q;
    LargeFile *large_files;
    size_t lf_len;
    size_t lf_cap;
    pthread_mutex_t lf_mu;

    dev_t root_dev;
    uint64_t min_dir_bytes;
    uint64_t min_file_bytes;
    const char *strip_prefix;
    size_t strip_prefix_len;
    const char **excludes;
    int exclude_cnt;

    volatile uint64_t err_count;
    volatile uint64_t dir_count;
    bool first_dir_json;
} ScanCtx;

static inline uint64_t hash_u64(uint64_t x) {
    x ^= x >> 33;
    x *= 0xff51afd7ed558ccdULL;
    x ^= x >> 33;
    x *= 0xc4ceb9fe1a85ec53ULL;
    x ^= x >> 33;
    return x;
}

static void ctx_init(ScanCtx *c) {
    memset(c, 0, sizeof(*c));
    for (int i = 0; i < INODE_SHARDS; i++) {
        pthread_mutex_init(&c->inodes[i].mu, NULL);
        c->inodes[i].cap = INIT_BUCKETS;
        c->inodes[i].keys = (InodeKey *)calloc(INIT_BUCKETS, sizeof(InodeKey));
        c->inodes[i].used = (uint8_t *)calloc(INIT_BUCKETS, 1);
    }
    c->q.cap = 16384;
    c->q.items = (DirNode **)malloc(c->q.cap * sizeof(DirNode *));
    pthread_mutex_init(&c->q.mu, NULL);
    pthread_cond_init(&c->q.cv, NULL);
    pthread_mutex_init(&c->lf_mu, NULL);
    c->first_dir_json = true;
}

static void dir_node_free(DirNode *n) {
    if (!n) return;
    for (size_t i = 0; i < n->child_len; i++) {
        dir_node_free(n->children[i]);
    }
    free(n->children);
    free(n->path);
    pthread_mutex_destroy(&n->mu);
    free(n);
}

static void ctx_destroy(ScanCtx *c, DirNode *root) {
    dir_node_free(root);
    for (int i = 0; i < INODE_SHARDS; i++) {
        free(c->inodes[i].keys);
        free(c->inodes[i].used);
        pthread_mutex_destroy(&c->inodes[i].mu);
    }
    free(c->q.items);
    pthread_mutex_destroy(&c->q.mu);
    pthread_cond_destroy(&c->q.cv);
    for (size_t i = 0; i < c->lf_len; i++) {
        free(c->large_files[i].path);
    }
    free(c->large_files);
    pthread_mutex_destroy(&c->lf_mu);
}

static bool inode_insert(ScanCtx *c, uint64_t dev, uint64_t ino) {
    uint64_t h = hash_u64(ino ^ (dev * 0x9e3779b97f4a7c15ULL));
    InodeShard *s = &c->inodes[h & (INODE_SHARDS - 1)];
    pthread_mutex_lock(&s->mu);
    if (s->len * 10 >= s->cap * 7) {
        size_t ncap = s->cap * 2;
        InodeKey *nkeys = (InodeKey *)calloc(ncap, sizeof(InodeKey));
        uint8_t *nused = (uint8_t *)calloc(ncap, 1);
        for (size_t i = 0; i < s->cap; i++) {
            if (s->used[i]) {
                uint64_t nh = hash_u64(s->keys[i].ino ^ (s->keys[i].dev * 0x9e3779b97f4a7c15ULL));
                size_t idx = nh & (ncap - 1);
                while (nused[idx]) idx = (idx + 1) & (ncap - 1);
                nused[idx] = 1;
                nkeys[idx] = s->keys[i];
            }
        }
        free(s->keys);
        free(s->used);
        s->keys = nkeys;
        s->used = nused;
        s->cap = ncap;
    }
    size_t idx = h & (s->cap - 1);
    while (s->used[idx]) {
        if (s->keys[idx].ino == ino && s->keys[idx].dev == dev) {
            pthread_mutex_unlock(&s->mu);
            return false;
        }
        idx = (idx + 1) & (s->cap - 1);
    }
    s->used[idx] = 1;
    s->keys[idx].dev = dev;
    s->keys[idx].ino = ino;
    s->len++;
    pthread_mutex_unlock(&s->mu);
    return true;
}

static void record_large_file(ScanCtx *c, const char *path, uint64_t phys, uint64_t app, int64_t mtime) {
    pthread_mutex_lock(&c->lf_mu);
    if (c->lf_len == c->lf_cap) {
        size_t ncap = c->lf_cap ? c->lf_cap * 2 : 512;
        LargeFile *nlf = (LargeFile *)realloc(c->large_files, ncap * sizeof(LargeFile));
        if (!nlf) {
            __sync_fetch_and_add(&c->err_count, 1);
            pthread_mutex_unlock(&c->lf_mu);
            return;
        }
        c->large_files = nlf;
        c->lf_cap = ncap;
    }
    char *dup = strdup(path);
    if (!dup) {
        __sync_fetch_and_add(&c->err_count, 1);
        pthread_mutex_unlock(&c->lf_mu);
        return;
    }
    c->large_files[c->lf_len].path = dup;
    c->large_files[c->lf_len].phys = phys;
    c->large_files[c->lf_len].app = app;
    c->large_files[c->lf_len].mtime = mtime;
    c->lf_len++;
    pthread_mutex_unlock(&c->lf_mu);
}

static DirNode *dir_node_new(const char *path, DirNode *parent, int depth, int64_t mtime) {
    DirNode *n = (DirNode *)calloc(1, sizeof(DirNode));
    n->path = strdup(path);
    n->parent = parent;
    n->depth = depth;
    n->mtime = mtime;
    pthread_mutex_init(&n->mu, NULL);
    return n;
}

static void dir_node_add_child(DirNode *parent, DirNode *child) {
    pthread_mutex_lock(&parent->mu);
    if (parent->child_len == parent->child_cap) {
        size_t ncap = parent->child_cap ? parent->child_cap * 2 : 8;
        DirNode **nc = (DirNode **)realloc(parent->children, ncap * sizeof(DirNode *));
        if (!nc) {
            pthread_mutex_unlock(&parent->mu);
            return;
        }
        parent->children = nc;
        parent->child_cap = ncap;
    }
    parent->children[parent->child_len++] = child;
    pthread_mutex_unlock(&parent->mu);
}

static void q_push(ScanCtx *c, DirNode *node) {
    pthread_mutex_lock(&c->q.mu);
    if (c->q.count == c->q.cap) {
        size_t ncap = c->q.cap * 2;
        DirNode **nitems = (DirNode **)malloc(ncap * sizeof(DirNode *));
        for (size_t i = 0; i < c->q.count; i++) {
            nitems[i] = c->q.items[(c->q.head + i) % c->q.cap];
        }
        free(c->q.items);
        c->q.items = nitems;
        c->q.head = 0;
        c->q.tail = c->q.count;
        c->q.cap = ncap;
    }
    c->q.items[c->q.tail] = node;
    c->q.tail = (c->q.tail + 1) % c->q.cap;
    c->q.count++;
    pthread_cond_signal(&c->q.cv);
    pthread_mutex_unlock(&c->q.mu);
}

static DirNode *q_pop(ScanCtx *c) {
    pthread_mutex_lock(&c->q.mu);
    while (c->q.count == 0 && !c->q.done) {
        if (c->q.active_workers == 0) {
            c->q.done = true;
            pthread_cond_broadcast(&c->q.cv);
            pthread_mutex_unlock(&c->q.mu);
            return NULL;
        }
        pthread_cond_wait(&c->q.cv, &c->q.mu);
    }
    if (c->q.done && c->q.count == 0) {
        pthread_mutex_unlock(&c->q.mu);
        return NULL;
    }
    DirNode *n = c->q.items[c->q.head];
    c->q.head = (c->q.head + 1) % c->q.cap;
    c->q.count--;
    c->q.active_workers++;
    pthread_mutex_unlock(&c->q.mu);
    return n;
}

static void q_finish_one(ScanCtx *c) {
    pthread_mutex_lock(&c->q.mu);
    c->q.active_workers--;
    if (c->q.active_workers == 0 && c->q.count == 0) {
        c->q.done = true;
        pthread_cond_broadcast(&c->q.cv);
    }
    pthread_mutex_unlock(&c->q.mu);
}

static bool should_skip_path(ScanCtx *c, const char *path) {
    if (strcmp(path, "/dev") == 0 || strcmp(path, "/Volumes") == 0) return true;
    if (strcmp(path, "/System/Volumes/Data/Volumes") == 0) return true;
    if (strcmp(path, "/System/Volumes/Data/dev") == 0) return true;
    for (int i = 0; i < c->exclude_cnt; i++) {
        if (c->excludes[i] && strcmp(path, c->excludes[i]) == 0) return true;
    }
    return false;
}

static void scan_dir(ScanCtx *c, DirNode *node, char *attrbuf, size_t attrbuf_sz) {
    int fd = open(node->path, O_RDONLY | O_DIRECTORY | O_NOFOLLOW);
    if (fd < 0) {
        __sync_fetch_and_add(&c->err_count, 1);
        return;
    }
    struct stat dir_st;
    if (fstat(fd, &dir_st) != 0 || dir_st.st_dev != c->root_dev) {
        close(fd);
        return;
    }
    __sync_fetch_and_add(&c->dir_count, 1);

    struct attrlist al;
    memset(&al, 0, sizeof(al));
    al.bitmapcount = ATTR_BIT_MAP_COUNT;
    al.commonattr = ATTR_CMN_RETURNED_ATTRS | ATTR_CMN_ERROR | ATTR_CMN_NAME |
                    ATTR_CMN_DEVID | ATTR_CMN_OBJTYPE | ATTR_CMN_MODTIME | ATTR_CMN_FILEID;
    al.fileattr = ATTR_FILE_LINKCOUNT | ATTR_FILE_TOTALSIZE | ATTR_FILE_ALLOCSIZE;

    uint64_t local_phys = 0;
    uint64_t local_app = 0;
    uint64_t local_files = 0;
    int64_t max_mtime = node->mtime;

    size_t base_len = strlen(node->path);
    bool need_slash = !(base_len == 1 && node->path[0] == '/');

    for (;;) {
        int ret = getattrlistbulk(fd, &al, attrbuf, attrbuf_sz, 0);
        if (ret < 0) {
            __sync_fetch_and_add(&c->err_count, 1);
            break;
        }
        if (ret == 0) break;

        char *p = attrbuf;
        for (int i = 0; i < ret; i++) {
            uint32_t entry_len = *(uint32_t *)p;
            char *cur = p + sizeof(uint32_t);
            p += entry_len;

            attribute_set_t returned = *(attribute_set_t *)cur;
            cur += sizeof(attribute_set_t);

            uint32_t err = 0;
            if (returned.commonattr & ATTR_CMN_ERROR) {
                err = *(uint32_t *)cur;
                cur += sizeof(uint32_t);
            }
            if (err != 0) {
                __sync_fetch_and_add(&c->err_count, 1);
                continue;
            }

            const char *name = NULL;
            if (returned.commonattr & ATTR_CMN_NAME) {
                attrreference_t nr = *(attrreference_t *)cur;
                name = cur + nr.attr_dataoffset;
                cur += sizeof(attrreference_t);
            }

            dev_t dev = c->root_dev;
            if (returned.commonattr & ATTR_CMN_DEVID) {
                dev = *(dev_t *)cur;
                cur += sizeof(dev_t);
            }

            fsobj_type_t objtype = VNON;
            if (returned.commonattr & ATTR_CMN_OBJTYPE) {
                objtype = *(fsobj_type_t *)cur;
                cur += sizeof(fsobj_type_t);
            }

            int64_t mtime = 0;
            if (returned.commonattr & ATTR_CMN_MODTIME) {
                struct timespec ts = *(struct timespec *)cur;
                mtime = (int64_t)ts.tv_sec;
                cur += sizeof(struct timespec);
            }

            uint64_t fileid = 0;
            if (returned.commonattr & ATTR_CMN_FILEID) {
                fileid = *(uint64_t *)cur;
                cur += sizeof(uint64_t);
            }

            uint32_t linkcount = 1;
            if (returned.fileattr & ATTR_FILE_LINKCOUNT) {
                linkcount = *(uint32_t *)cur;
                cur += sizeof(uint32_t);
            }

            off_t totalsize = 0;
            if (returned.fileattr & ATTR_FILE_TOTALSIZE) {
                totalsize = *(off_t *)cur;
                cur += sizeof(off_t);
            }

            off_t allocsize = 0;
            if (returned.fileattr & ATTR_FILE_ALLOCSIZE) {
                allocsize = *(off_t *)cur;
                cur += sizeof(off_t);
            }

            if (!name || strcmp(name, ".") == 0 || strcmp(name, "..") == 0) continue;
            if (dev != c->root_dev) continue;
            if (mtime > max_mtime) max_mtime = mtime;

            if (objtype == VDIR) {
                size_t nlen = strlen(name);
                char *child_path = (char *)malloc(base_len + nlen + 2);
                memcpy(child_path, node->path, base_len);
                if (need_slash) {
                    child_path[base_len] = '/';
                    memcpy(child_path + base_len + 1, name, nlen + 1);
                } else {
                    memcpy(child_path + base_len, name, nlen + 1);
                }
                if (!should_skip_path(c, child_path)) {
                    DirNode *child = dir_node_new(child_path, node, node->depth + 1, mtime);
                    dir_node_add_child(node, child);
                    q_push(c, child);
                }
                free(child_path);
            } else if (objtype == VREG) {
                bool count_it = true;
                if (linkcount > 1 && fileid != 0) {
                    count_it = inode_insert(c, (uint64_t)dev, fileid);
                }
                if (count_it) {
                    uint64_t phys = allocsize > 0 ? (uint64_t)allocsize : 0;
                    uint64_t app = totalsize > 0 ? (uint64_t)totalsize : 0;
                    local_phys += phys;
                    local_app += app;
                    local_files++;
                    if (phys >= c->min_file_bytes) {
                        size_t nlen = strlen(name);
                        char *fpath = (char *)malloc(base_len + nlen + 2);
                        memcpy(fpath, node->path, base_len);
                        if (need_slash) {
                            fpath[base_len] = '/';
                            memcpy(fpath + base_len + 1, name, nlen + 1);
                        } else {
                            memcpy(fpath + base_len, name, nlen + 1);
                        }
                        record_large_file(c, fpath, phys, app, mtime);
                        free(fpath);
                    }
                }
            }
        }
    }

    close(fd);
    node->self_phys = local_phys;
    node->self_app = local_app;
    node->self_files = local_files;
    node->mtime = max_mtime;
}

static void *worker_main(void *arg) {
    ScanCtx *c = (ScanCtx *)arg;
    const size_t bufsz = 128 * 1024;
    char *buf = (char *)malloc(bufsz);
    for (;;) {
        DirNode *n = q_pop(c);
        if (!n) break;
        scan_dir(c, n, buf, bufsz);
        q_finish_one(c);
    }
    free(buf);
    return NULL;
}

static void rollup(DirNode *n) {
    uint64_t tp = n->self_phys;
    uint64_t ta = n->self_app;
    uint64_t tf = n->self_files;
    int64_t mt = n->mtime;
    for (size_t i = 0; i < n->child_len; i++) {
        rollup(n->children[i]);
        tp += n->children[i]->total_phys;
        ta += n->children[i]->total_app;
        tf += n->children[i]->total_files;
        if (n->children[i]->mtime > mt) mt = n->children[i]->mtime;
    }
    n->total_phys = tp;
    n->total_app = ta;
    n->total_files = tf;
    n->mtime = mt;
}

static void write_json_str(ScanCtx *c, FILE *f, const char *s) {
    if (c->strip_prefix && c->strip_prefix_len > 0 && strncmp(s, c->strip_prefix, c->strip_prefix_len) == 0) {
        s += c->strip_prefix_len;
        if (*s == '\0') s = "/";
    }
    fputc('"', f);
    for (const unsigned char *p = (const unsigned char *)s; *p; p++) {
        switch (*p) {
            case '"': fputs("\\\"", f); break;
            case '\\': fputs("\\\\", f); break;
            case '\b': fputs("\\b", f); break;
            case '\f': fputs("\\f", f); break;
            case '\n': fputs("\\n", f); break;
            case '\r': fputs("\\r", f); break;
            case '\t': fputs("\\t", f); break;
            default:
                if (*p < 0x20) fprintf(f, "\\u%04x", *p);
                else fputc(*p, f);
        }
    }
    fputc('"', f);
}

static void dump_dirs_flat(ScanCtx *c, FILE *f, DirNode *n) {
    if (n->total_phys >= c->min_dir_bytes || n->depth <= 2) {
        if (!c->first_dir_json) fputs(",\n", f);
        c->first_dir_json = false;
        fputs("    {\"path\":", f);
        write_json_str(c, f, n->path);
        fprintf(f, ",\"depth\":%d,\"phys\":%" PRIu64 ",\"app\":%" PRIu64 ",\"self_phys\":%" PRIu64 ",\"files\":%" PRIu64 ",\"mtime\":%" PRId64 "}",
                n->depth, n->total_phys, n->total_app, n->self_phys, n->total_files, n->mtime);
        for (size_t i = 0; i < n->child_len; i++) {
            dump_dirs_flat(c, f, n->children[i]);
        }
    }
}

static int cmp_lf_desc(const void *a, const void *b) {
    const LargeFile *fa = (const LargeFile *)a;
    const LargeFile *fb = (const LargeFile *)b;
    if (fb->phys > fa->phys) return 1;
    if (fb->phys < fa->phys) return -1;
    return 0;
}

static double now_ms(void) {
    struct timeval tv;
    gettimeofday(&tv, NULL);
    return tv.tv_sec * 1000.0 + tv.tv_usec / 1000.0;
}

int dl_fast_scan(
    const char *root_path,
    const char *out_json_path,
    uint64_t min_dir_bytes,
    uint64_t min_file_bytes,
    const char *strip_prefix,
    int nthreads,
    const char **excludes,
    int exclude_cnt
) {
    struct stat st;
    if (lstat(root_path, &st) != 0) {
        return errno ? errno : 1;
    }
    if (nthreads < 1) nthreads = 1;
    if (nthreads > 32) nthreads = 32;

    ScanCtx ctx;
    ctx_init(&ctx);
    ctx.root_dev = st.st_dev;
    ctx.min_dir_bytes = min_dir_bytes;
    ctx.min_file_bytes = min_file_bytes;
    ctx.strip_prefix = strip_prefix;
    ctx.strip_prefix_len = strip_prefix ? strlen(strip_prefix) : 0;
    ctx.excludes = excludes;
    ctx.exclude_cnt = exclude_cnt;

    double t0 = now_ms();
    DirNode *root = dir_node_new(root_path, NULL, 0, st.st_mtime);
    bool skip_root = should_skip_path(&ctx, root_path);
    if (!skip_root) {
        q_push(&ctx, root);

        pthread_t *threads = (pthread_t *)malloc((size_t)nthreads * sizeof(pthread_t));
        for (int i = 0; i < nthreads; i++) {
            pthread_create(&threads[i], NULL, worker_main, &ctx);
        }
        for (int i = 0; i < nthreads; i++) {
            pthread_join(threads[i], NULL);
        }
        free(threads);

        rollup(root);
        if (ctx.lf_len > 1) {
            qsort(ctx.large_files, ctx.lf_len, sizeof(LargeFile), cmp_lf_desc);
        }
    }
    double elapsed_ms = now_ms() - t0;

    FILE *f = fopen(out_json_path, "w");
    if (!f) {
        int e = errno ? errno : 1;
        ctx_destroy(&ctx, root);
        return e;
    }

    fprintf(f, "{\n");
    fprintf(f, "  \"root\": "); write_json_str(&ctx, f, root_path); fprintf(f, ",\n");
    fprintf(f, "  \"elapsed_ms\": %.1f,\n", elapsed_ms);
    fprintf(f, "  \"total_phys\": %" PRIu64 ",\n", root->total_phys);
    fprintf(f, "  \"total_app\": %" PRIu64 ",\n", root->total_app);
    fprintf(f, "  \"total_files\": %" PRIu64 ",\n", root->total_files);
    fprintf(f, "  \"total_dirs\": %" PRIu64 ",\n", ctx.dir_count);
    fprintf(f, "  \"errors\": %" PRIu64 ",\n", ctx.err_count);
    fprintf(f, "  \"dirs\": [\n");
    if (!skip_root) {
        dump_dirs_flat(&ctx, f, root);
    }
    fprintf(f, "\n  ],\n");
    fprintf(f, "  \"large_files\": [\n");
    for (size_t i = 0; i < ctx.lf_len; i++) {
        if (i > 0) fputs(",\n", f);
        fputs("    {\"path\":", f);
        write_json_str(&ctx, f, ctx.large_files[i].path);
        fprintf(f, ",\"phys\":%" PRIu64 ",\"app\":%" PRIu64 ",\"mtime\":%" PRId64 "}",
                ctx.large_files[i].phys, ctx.large_files[i].app, ctx.large_files[i].mtime);
    }
    fprintf(f, "\n  ]\n}\n");
    fclose(f);

    ctx_destroy(&ctx, root);
    return 0;
}
