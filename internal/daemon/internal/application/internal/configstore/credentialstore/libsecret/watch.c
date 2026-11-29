#include "wallet.h"

typedef struct {
    GMainLoop *loop;
    Status result;
} Watch;

static void stop_watch(Watch *watch, Status result)
{
    watch->result = result;
    g_main_loop_quit(watch->loop);
}

static void watch_signal(GDBusConnection *bus, const gchar *sender, const gchar *path,
                         const gchar *interface, const gchar *member, GVariant *parameters,
                         gpointer data)
{
    (void) bus;
    (void) sender;
    (void) path;
    if (g_str_equal(interface, "org.freedesktop.DBus.Properties")) {
        if (!g_variant_is_of_type(parameters, G_VARIANT_TYPE("(sa{sv}as)")))
            return;
        const char *changed_interface;
        g_autoptr(GVariant) changed = NULL;
        g_auto(GStrv) invalidated = NULL;
        g_variant_get(parameters, "(&s@a{sv}^as)", &changed_interface, &changed, &invalidated);
        if (!g_str_equal(changed_interface, SECRET_COLLECTION_INTERFACE) &&
            !g_str_equal(changed_interface, SECRET_ITEM_INTERFACE))
            return;
        gboolean locked;
        if (!g_variant_lookup(changed, "Locked", "b", &locked) &&
            !g_strv_contains((const gchar *const *) invalidated, "Locked"))
            return;
    } else if (g_str_equal(interface, SECRET_SERVICE_INTERFACE) &&
               !g_str_equal(member, "CollectionChanged") &&
               !g_str_equal(member, "CollectionCreated") &&
               !g_str_equal(member, "CollectionDeleted")) {
        return;
    }
    stop_watch(data, OK);
}

static void watch_bus_closed(GDBusConnection *bus, gboolean peer_vanished,
                             GError *error, gpointer data)
{
    (void) bus;
    (void) peer_vanished;
    (void) error;
    stop_watch(data, UNAVAILABLE);
}

static gboolean watch_canceled(GCancellable *cancellable, gpointer data)
{
    (void) cancellable;
    stop_watch(data, CANCELED);
    return G_SOURCE_REMOVE;
}

Status watch_wallet(const Request *request, GCancellable *cancellable)
{
    g_autoptr(GMainContext) context = g_main_context_new();
    g_autoptr(GMainLoop) loop = g_main_loop_new(context, FALSE);
    Watch watch = { .loop = loop, .result = UNAVAILABLE };
    g_main_context_push_thread_default(context);

    g_autoptr(GDBusConnection) bus = g_bus_get_sync(G_BUS_TYPE_SESSION, cancellable, NULL);
    if (bus == NULL) {
        g_main_context_pop_thread_default(context);
        return UNAVAILABLE;
    }
    g_dbus_connection_set_exit_on_close(bus, FALSE);
    guint owner_signal = g_dbus_connection_signal_subscribe(
        bus, "org.freedesktop.DBus", "org.freedesktop.DBus", "NameOwnerChanged",
        "/org/freedesktop/DBus", SECRET_SERVICE_NAME, G_DBUS_SIGNAL_FLAGS_NONE, watch_signal, &watch, NULL);
    guint collection_signal = g_dbus_connection_signal_subscribe(
        bus, SECRET_SERVICE_NAME, SECRET_SERVICE_INTERFACE, NULL,
        SECRET_SERVICE_PATH, NULL, G_DBUS_SIGNAL_FLAGS_NONE, watch_signal, &watch, NULL);
    guint properties_signal = g_dbus_connection_signal_subscribe(
        bus, SECRET_SERVICE_NAME, "org.freedesktop.DBus.Properties", "PropertiesChanged",
        NULL, NULL, G_DBUS_SIGNAL_FLAGS_NONE, watch_signal, &watch, NULL);
    gulong closed = g_signal_connect(bus, "closed", G_CALLBACK(watch_bus_closed), &watch);
    g_autoptr(GSource) canceled = g_cancellable_source_new(cancellable);
    g_source_set_callback(canceled, G_SOURCE_FUNC(watch_canceled), &watch, NULL);
    g_source_attach(canceled, context);

    /* Subscribe before checking to cover a change since the caller's read.
     * Checking object metadata never opens a prompt or an encrypted session. */
    Status status = wallet_readiness(bus, request, cancellable);
    if (status == OK || status == MISSING) {
        watch.result = OK;
    } else if ((status == LOCKED || status == NO_PROVIDER) && !g_dbus_connection_is_closed(bus)) {
        g_main_loop_run(loop);
    }

    g_signal_handler_disconnect(bus, closed);
    g_dbus_connection_signal_unsubscribe(bus, properties_signal);
    g_dbus_connection_signal_unsubscribe(bus, collection_signal);
    g_dbus_connection_signal_unsubscribe(bus, owner_signal);
    g_main_context_pop_thread_default(context);
    return watch.result;
}
