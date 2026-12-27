// One virtual keyboard for a whole headless session, with the arguments of wtype.
//
// wtype makes a keyboard for each call, numbers its keys from 1 and hands the keymap back when it exits. A busy Qt app
// reads the key and that change together, looks the number up in the new keymap for its shortcuts, and takes Ctrl+Y for
// Ctrl+Escape. Here the keymap only ever grows, so a number never changes its meaning.
//
// Reads from stdin one call at a time: the number of arguments and then each of them, every one ending in a NUL byte.
// Writes a byte to stdout once the compositor has it.
#define _GNU_SOURCE
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/mman.h>
#include <unistd.h>
#include <wayland-client.h>
#include <xkbcommon/xkbcommon.h>
#include "vk.h"

enum { KEYS = 240 };

static struct wl_display *display;
static struct wl_seat *seat;
static struct zwp_virtual_keyboard_manager_v1 *manager;
static struct zwp_virtual_keyboard_v1 *keyboard;
static xkb_keysym_t keys[KEYS];
static int count, sent;
static uint32_t held, now;

static void die(const char *what, const char *arg) {
    fprintf(stderr, "kbd: %s %s\n", what, arg);
    exit(1);
}

static void global(void *data, struct wl_registry *registry, uint32_t name, const char *interface, uint32_t version) {
    if (!strcmp(interface, wl_seat_interface.name))
        seat = wl_registry_bind(registry, name, &wl_seat_interface, 1);
    else if (!strcmp(interface, zwp_virtual_keyboard_manager_v1_interface.name))
        manager = wl_registry_bind(registry, name, &zwp_virtual_keyboard_manager_v1_interface, 1);
}

static void removed(void *data, struct wl_registry *registry, uint32_t name) {}

static const struct wl_registry_listener listener = {global, removed};

// the number of the key that types sym, from 1
static int number(xkb_keysym_t sym) {
    for (int i = 0; i < count; i++)
        if (keys[i] == sym)
            return i + 1;
    if (count == KEYS)
        die("too many different keys", "");
    keys[count++] = sym;
    return count;
}

static void send_keymap(void) {
    if (sent == count)
        return;
    int fd = memfd_create("keymap", MFD_CLOEXEC);
    FILE *file = fd < 0 ? NULL : fdopen(dup(fd), "w");
    if (!file)
        die("no memory for", "the keymap");
    fprintf(file, "xkb_keymap {\nxkb_keycodes \"k\" {\nminimum = 8;\nmaximum = %d;\n", KEYS + 8);
    for (int i = 1; i <= count; i++)
        fprintf(file, "<K%d> = %d;\n", i, i + 8);
    fprintf(file, "};\nxkb_types \"k\" { include \"complete\" };\nxkb_compatibility \"k\" { include \"complete\" };\n");
    fprintf(file, "xkb_symbols \"k\" {\n");
    for (int i = 1; i <= count; i++) {
        char name[64];
        xkb_keysym_get_name(keys[i - 1], name, sizeof name);
        fprintf(file, "key <K%d> {[ %s ]};\n", i, name);
    }
    fprintf(file, "};\n};\n");
    fputc(0, file);
    long size = ftell(file);
    fclose(file);
    zwp_virtual_keyboard_v1_keymap(keyboard, WL_KEYBOARD_KEYMAP_FORMAT_XKB_V1, fd, size);
    close(fd);
    sent = count;
    // a new keymap forgets the modifiers that are held
    zwp_virtual_keyboard_v1_modifiers(keyboard, held, 0, 0, 0);
}

static void wait_ms(const char *ms) {
    wl_display_roundtrip(display);
    usleep(1000 * strtoul(ms, NULL, 10));
}

static void key(int code, int down) {
    zwp_virtual_keyboard_v1_key(keyboard, ++now, code, down);
}

static uint32_t modifier(const char *name) {
    static const struct { const char *name; uint32_t mask; } all[] = {
        {"shift", 1}, {"capslock", 2}, {"ctrl", 4}, {"alt", 8}, {"logo", 64}, {"win", 64}, {"altgr", 128},
    };
    for (size_t i = 0; i < sizeof all / sizeof *all; i++)
        if (!strcasecmp(name, all[i].name))
            return all[i].mask;
    die("unknown modifier", name);
    return 0;
}

static int named(const char *name) {
    xkb_keysym_t sym = xkb_keysym_from_name(name, XKB_KEYSYM_CASE_INSENSITIVE);
    if (sym == XKB_KEY_NoSymbol)
        die("unknown key", name);
    return number(sym);
}

// the next character of UTF-8 that is known to be valid
static uint32_t next(const unsigned char **at) {
    const unsigned char *s = *at;
    int more = *s < 0x80 ? 0 : *s < 0xe0 ? 1 : *s < 0xf0 ? 2 : 3;
    uint32_t c = *s++ & (more ? 0x3f >> more : 0x7f);
    while (more-- > 0 && *s)
        c = c << 6 | (*s++ & 0x3f);
    *at = s;
    return c;
}

static int character(uint32_t c) {
    return number(c == '\n' ? XKB_KEY_Return : c == '\t' ? XKB_KEY_Tab : xkb_utf32_to_keysym(c));
}

static void type(const char *text, const char *delay) {
    for (const unsigned char *s = (const unsigned char *)text; *s;) {
        int code = character(next(&s));
        key(code, 1);
        key(code, 0);
        wait_ms(delay);
    }
}

// All keys of a call get into the keymap before anything of it is sent, so it doesn't change between a modifier and
// its key.
static void learn(int n, char **args) {
    for (int i = 0; i < n; i++) {
        const char *a = args[i];
        if (a[0] != '-' || !a[1]) {
            for (const unsigned char *s = (const unsigned char *)a; *s;)
                character(next(&s));
        } else if (++i < n && (!strcmp(a, "-k") || !strcmp(a, "-P") || !strcmp(a, "-p"))) {
            named(args[i]);
        }
    }
    send_keymap();
}

static void run(int n, char **args) {
    const char *delay = "0";
    for (int i = 0; i < n; i++) {
        const char *a = args[i];
        if (a[0] != '-' || !a[1]) {
            type(a, delay);
            continue;
        }
        if (++i == n)
            die("no value for", a);
        const char *value = args[i];
        if (!strcmp(a, "-M") || !strcmp(a, "-m")) {
            held = a[1] == 'M' ? held | modifier(value) : held & ~modifier(value);
            zwp_virtual_keyboard_v1_modifiers(keyboard, held, 0, 0, 0);
        } else if (!strcmp(a, "-k")) {
            int code = named(value);
            key(code, 1);
            key(code, 0);
        } else if (!strcmp(a, "-P") || !strcmp(a, "-p")) {
            key(named(value), a[1] == 'P');
        } else if (!strcmp(a, "-s")) {
            wait_ms(value);
        } else if (!strcmp(a, "-d")) {
            delay = value;
        } else {
            die("unknown option", a);
        }
    }
}

static char *word(void) {
    char *line = NULL;
    size_t size = 0;
    if (getdelim(&line, &size, 0, stdin) < 0)
        exit(0);
    return line;
}

int main(void) {
    display = wl_display_connect(NULL);
    if (!display)
        die("no", "compositor");
    wl_registry_add_listener(wl_display_get_registry(display), &listener, NULL);
    wl_display_roundtrip(display);
    if (!seat || !manager)
        die("the compositor has no", "virtual keyboard");
    keyboard = zwp_virtual_keyboard_manager_v1_create_virtual_keyboard(manager, seat);
    // hyprctl's send_shortcut looks its keys up in the keyboard used last, so the usual ones are there from the start
    static const xkb_keysym_t usual[] = {
        XKB_KEY_Escape, XKB_KEY_Tab, XKB_KEY_Return, XKB_KEY_BackSpace, XKB_KEY_Delete, XKB_KEY_Insert, XKB_KEY_Home,
        XKB_KEY_End, XKB_KEY_Prior, XKB_KEY_Next, XKB_KEY_Left, XKB_KEY_Up, XKB_KEY_Right, XKB_KEY_Down, XKB_KEY_Menu,
    };
    for (size_t i = 0; i < sizeof usual / sizeof *usual; i++)
        number(usual[i]);
    for (xkb_keysym_t sym = XKB_KEY_F1; sym <= XKB_KEY_F12; sym++)
        number(sym);
    for (uint32_t c = ' '; c <= '~'; c++)
        if (c < 'A' || c > 'Z')
            number(xkb_utf32_to_keysym(c));
    send_keymap();
    for (;;) {
        char *first = word();
        int n = atoi(first);
        free(first);
        char **args = calloc(n + 1, sizeof *args);
        for (int i = 0; i < n; i++)
            args[i] = word();
        learn(n, args);
        run(n, args);
        if (wl_display_roundtrip(display) < 0)
            die("the compositor", "went away");
        for (int i = 0; i < n; i++)
            free(args[i]);
        free(args);
        if (write(STDOUT_FILENO, ".", 1) != 1)
            return 1;
    }
}
