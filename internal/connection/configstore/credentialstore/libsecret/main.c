#define _DEFAULT_SOURCE

#include "protocol.h"
#include "wallet.h"

#include <glib-unix.h>
#include <signal.h>
#include <string.h>
#include <sys/resource.h>
#include <unistd.h>

enum {
    READ_WRITE_TIMEOUT_MS = 2000,
    INTERACTIVE_TIMEOUT_MS = 20000,
};

typedef struct {
    GCancellable *cancellable;
    gint reason;
} Deadline;

static gboolean interrupt(Deadline *deadline, Status reason)
{
    if (g_atomic_int_compare_and_exchange(&deadline->reason, OK, reason))
        g_cancellable_cancel(deadline->cancellable);
    return G_SOURCE_REMOVE;
}

static gboolean deadline_reached(gpointer data)
{
    return interrupt(data, TIMEOUT);
}

static gboolean termination_requested(gpointer data)
{
    return interrupt(data, CANCELED);
}

static gpointer run_deadline_loop(gpointer data)
{
    g_main_loop_run(data);
    return NULL;
}

static gboolean quit_deadline_loop(gpointer data)
{
    g_main_loop_quit(data);
    return G_SOURCE_REMOVE;
}

static void attach_source(GMainContext *context, GSource *source,
                          GSourceFunc callback, gpointer data)
{
    g_source_set_callback(source, callback, data, NULL);
    g_source_attach(source, context);
    g_source_unref(source);
}

int main(void)
{
    /* A crash artifact must not contain credentials from the private pipe. */
    const struct rlimit no_core = { 0, 0 };
    (void) setrlimit(RLIMIT_CORE, &no_core);

    Request request = { 0 };
    SecretValue *reply = NULL;
    Status status = INVALID_REQUEST;
    if (read_request(&request)) {
        gboolean write_dispatched = FALSE;
        status = UNAVAILABLE;
        if (getuid() == geteuid() && configure_session_bus()) {
            g_autoptr(GMainContext) context = g_main_context_new();
            g_autoptr(GMainLoop) loop = g_main_loop_new(context, FALSE);
            g_autoptr(GCancellable) cancellable = g_cancellable_new();
            Deadline deadline = { .cancellable = cancellable, .reason = OK };
            guint timeout = request.operation == UNLOCK || request.operation == WATCH
                ? INTERACTIVE_TIMEOUT_MS : READ_WRITE_TIMEOUT_MS;
            attach_source(context, g_timeout_source_new(timeout), deadline_reached, &deadline);
            attach_source(context, g_unix_signal_source_new(SIGTERM), termination_requested, &deadline);
            GThread *watcher = g_thread_new("deadline", run_deadline_loop, loop);
            status = request.operation == WATCH
                ? watch_wallet(&request, cancellable)
                : wallet_request(&request, cancellable, &reply, &write_dispatched);
            attach_source(context, g_idle_source_new(), quit_deadline_loop, loop);
            g_thread_join(watcher);
            gint reason = g_atomic_int_get(&deadline.reason);
            if (status != OK && reason != OK)
                status = (Status) reason;
        }
        if (request.operation == PUT && !write_dispatched) {
            if (status == UNAVAILABLE)
                status = UNAVAILABLE_BEFORE_WRITE;
            else if (status == TIMEOUT)
                status = TIMEOUT_BEFORE_WRITE;
            else if (status == CANCELED)
                status = CANCELED_BEFORE_WRITE;
        }
    }

    explicit_bzero(request.secret, sizeof(request.secret));
    gsize length = 0;
    const char *bytes = status == OK && reply != NULL ? secret_value_get(reply, &length) : NULL;
    gboolean written = write_response(status, bytes, length);
    if (reply != NULL)
        secret_value_unref(reply);
    return written ? 0 : 1;
}
