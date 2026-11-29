#define _DEFAULT_SOURCE
/* The non-prompting create call uses libsecret's D-Bus secret encoder. */
#define SECRET_API_SUBJECT_TO_CHANGE

#include <errno.h>
#include <gio/gio.h>
#include <glib-unix.h>
#include <libsecret/secret.h>
#include <signal.h>
#include <stdint.h>
#include <string.h>
#include <sys/resource.h>
#include <unistd.h>

/* Private stdio protocol with the Go credential store. Each process handles one
 * bounded frame. No account or secret is accepted on the command line. */
enum {
    HEADER_SIZE = 10,
    VERSION = 1,
    REFERENCE_SIZE = 32,
    MAX_SECRET_SIZE = 2560,
    READ_WRITE_TIMEOUT_MS = 2000,
    INTERACTIVE_TIMEOUT_MS = 20000,
};

typedef enum {
    GET = 1,
    PUT = 2,
    DELETE = 3,
    UNLOCK = 4,
    WATCH = 5,
} Operation;

typedef enum {
    OK = 0,
    MISSING = 1,
    LOCKED = 2,
    UNAVAILABLE = 3,
    NO_PROVIDER = 4,
    TIMEOUT = 5,
    CANCELED = 6,
    FAILURE = 7,
    INVALID_REQUEST = 8,
    INSECURE_TRANSPORT = 9,
    UNAVAILABLE_BEFORE_WRITE = 10,
    TIMEOUT_BEFORE_WRITE = 11,
    CANCELED_BEFORE_WRITE = 12,
} Status;

typedef struct {
    Operation operation;
    char reference[REFERENCE_SIZE + 1];
    uint8_t secret[MAX_SECRET_SIZE];
    size_t length;
} Request;

typedef struct {
    GCancellable *cancellable;
    gint reason;
} Deadline;

static const uint8_t magic[] = { 'S', 'V', 'C', 'R' };
static const char app_id[] = "io.github.CaelestisAstesia.Sidravia";
static const char provider_name[] = "org.freedesktop.secrets";
static const char service_interface[] = "org.freedesktop.Secret.Service";
static const char collection_interface[] = "org.freedesktop.Secret.Collection";
static const char item_interface[] = "org.freedesktop.Secret.Item";
static const char encrypted_algorithm[] = "dh-ietf1024-sha256-aes128-cbc-pkcs7";

static ssize_t read_retry(void *buffer, size_t size)
{
    ssize_t count;
    do {
        count = read(STDIN_FILENO, buffer, size);
    } while (count < 0 && errno == EINTR);
    return count;
}

static gboolean read_exact(void *buffer, size_t size)
{
    uint8_t *bytes = buffer;
    while (size != 0) {
        ssize_t count = read_retry(bytes, size);
        if (count <= 0)
            return FALSE;
        bytes += count;
        size -= (size_t) count;
    }
    return TRUE;
}

static gboolean write_exact(const void *buffer, size_t size)
{
    const uint8_t *bytes = buffer;
    while (size != 0) {
        ssize_t count = write(STDOUT_FILENO, bytes, size);
        if (count < 0 && errno == EINTR)
            continue;
        if (count <= 0)
            return FALSE;
        bytes += count;
        size -= (size_t) count;
    }
    return TRUE;
}

static gboolean read_request(Request *request)
{
    uint8_t header[HEADER_SIZE];
    if (!read_exact(header, sizeof(header)) ||
        memcmp(header, magic, sizeof(magic)) != 0 ||
        header[4] != VERSION || header[5] < GET || header[5] > WATCH ||
        header[6] != 0 || header[7] != REFERENCE_SIZE)
        return FALSE;
    request->operation = (Operation) header[5];
    request->length = (size_t) header[8] * 256 + header[9];
    if (request->length > MAX_SECRET_SIZE ||
        (request->operation != PUT && request->length != 0) ||
        !read_exact(request->reference, REFERENCE_SIZE))
        return FALSE;
    for (size_t i = 0; i < REFERENCE_SIZE; i++) {
        char c = request->reference[i];
        if (!(c >= '0' && c <= '9') && !(c >= 'a' && c <= 'f'))
            return FALSE;
    }
    if (!read_exact(request->secret, request->length))
        return FALSE;
    uint8_t trailing;
    return read_retry(&trailing, 1) == 0;
}

static gboolean write_response(Status status, SecretValue *secret)
{
    gsize length = 0;
    const char *bytes = secret == NULL ? NULL : secret_value_get(secret, &length);
    uint8_t header[HEADER_SIZE] = {
        'S', 'V', 'C', 'R', VERSION, (uint8_t) status, 0, 0,
        (uint8_t) (length >> 8), (uint8_t) length,
    };
    return write_exact(header, sizeof(header)) && write_exact(bytes, length);
}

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

/* A healthy user bus with no discoverable provider is only an observation.
 * Whether there is a previously configured wallet is decided by the caller. */
static gboolean configure_session_bus(void)
{
    const char *address = g_getenv("DBUS_SESSION_BUS_ADDRESS");
    if (address != NULL && address[0] != '\0') {
        return (g_str_has_prefix(address, "unix:path=/") ||
                g_str_has_prefix(address, "unix:abstract=")) &&
            strchr(address, ';') == NULL && g_dbus_is_address(address);
    }
    const char *runtime = g_getenv("XDG_RUNTIME_DIR");
    if (runtime == NULL || !g_path_is_absolute(runtime))
        return FALSE;
    g_autofree char *path = g_build_filename(runtime, "bus", NULL);
    g_autofree char *escaped = g_dbus_address_escape_value(path);
    g_autofree char *value = g_strconcat("unix:path=", escaped, NULL);
    return g_setenv("DBUS_SESSION_BUS_ADDRESS", value, TRUE);
}

static gboolean no_such_object(const GError *error)
{
    return g_error_matches(error, SECRET_ERROR, SECRET_ERROR_NO_SUCH_OBJECT) ||
        g_error_matches(error, G_DBUS_ERROR, G_DBUS_ERROR_UNKNOWN_OBJECT);
}

static Status classify_error(const GError *error)
{
    if (error == NULL)
        return FAILURE;
    if (g_error_matches(error, G_IO_ERROR, G_IO_ERROR_CANCELLED))
        return CANCELED;
    if (g_error_matches(error, G_IO_ERROR, G_IO_ERROR_TIMED_OUT) ||
        g_error_matches(error, G_DBUS_ERROR, G_DBUS_ERROR_NO_REPLY) ||
        g_error_matches(error, G_DBUS_ERROR, G_DBUS_ERROR_TIMEOUT))
        return TIMEOUT;
    if (g_error_matches(error, SECRET_ERROR, SECRET_ERROR_IS_LOCKED))
        return LOCKED;
    if (no_such_object(error) ||
        g_error_matches(error, G_DBUS_ERROR, G_DBUS_ERROR_NAME_HAS_NO_OWNER) ||
        g_error_matches(error, G_DBUS_ERROR, G_DBUS_ERROR_SERVICE_UNKNOWN) ||
        g_error_matches(error, G_DBUS_ERROR, G_DBUS_ERROR_DISCONNECTED) ||
        g_error_matches(error, G_IO_ERROR, G_IO_ERROR_CLOSED) ||
        g_error_matches(error, G_IO_ERROR, G_IO_ERROR_NOT_CONNECTED))
        return UNAVAILABLE;
    return FAILURE;
}

static GVariant *bus_call(GDBusConnection *bus, const char *method,
                          GVariant *arguments, const GVariantType *type,
                          GCancellable *cancellable, GError **error)
{
    return g_dbus_connection_call_sync(bus, "org.freedesktop.DBus",
                                       "/org/freedesktop/DBus", "org.freedesktop.DBus",
                                       method, arguments, type, G_DBUS_CALL_FLAGS_NONE,
                                       -1, cancellable, error);
}

static Status get_owner(GDBusConnection *bus, GCancellable *cancellable, char **owner)
{
    g_autoptr(GError) error = NULL;
    g_autoptr(GVariant) response = bus_call(bus, "GetNameOwner",
                                            g_variant_new("(s)", provider_name),
                                            G_VARIANT_TYPE("(s)"), cancellable, &error);
    if (response == NULL) {
        if (g_error_matches(error, G_DBUS_ERROR, G_DBUS_ERROR_NAME_HAS_NO_OWNER))
            return NO_PROVIDER;
        return classify_error(error);
    }
    g_variant_get(response, "(s)", owner);
    return OK;
}

static Status discover_provider(GDBusConnection *bus, GCancellable *cancellable, char **owner)
{
    Status status = get_owner(bus, cancellable, owner);
    if (status != NO_PROVIDER)
        return status;

    g_autoptr(GError) error = NULL;
    g_autoptr(GVariant) activatable = bus_call(bus, "ListActivatableNames", NULL,
                                               G_VARIANT_TYPE("(as)"), cancellable, &error);
    if (activatable == NULL)
        return classify_error(error);

    g_auto(GStrv) names = NULL;
    g_variant_get(activatable, "(^as)", &names);
    if (g_strv_contains((const gchar *const *) names, provider_name)) {
        g_autoptr(GVariant) started = bus_call(bus, "StartServiceByName",
                                                g_variant_new("(su)", provider_name, 0u),
                                                G_VARIANT_TYPE("(u)"), cancellable, &error);
        if (started == NULL)
            return classify_error(error);
        status = get_owner(bus, cancellable, owner);
        return status == NO_PROVIDER ? UNAVAILABLE : status;
    }

    /* KDE may start via PAM and advertise only compatibility names before
     * reaching the graphical session. Recheck the owner after discovery. */
    status = get_owner(bus, cancellable, owner);
    if (status != NO_PROVIDER)
        return status;
    if (g_strv_contains((const gchar *const *) names, "org.kde.secretservicecompat") ||
        g_strv_contains((const gchar *const *) names, "org.kde.kwalletd6") ||
        g_strv_contains((const gchar *const *) names, "org.kde.kwalletd5"))
        return UNAVAILABLE;
    return NO_PROVIDER;
}

static Status find_item(SecretService *service, GHashTable *attributes,
                        GCancellable *cancellable, SecretItem **item)
{
    g_autoptr(GError) error = NULL;
    GList *items = secret_service_search_sync(service, NULL, attributes,
                                              SECRET_SEARCH_ALL, cancellable, &error);
    Status status = MISSING;
    if (error != NULL) {
        status = classify_error(error);
    } else if (items != NULL) {
        if (items->next != NULL) {
            status = FAILURE;
        } else {
            *item = g_object_ref(items->data);
            status = secret_item_get_locked(*item) ? LOCKED : OK;
        }
    }
    g_list_free_full(items, g_object_unref);
    return status;
}

static Status ensure_encrypted_session(SecretService *service, GCancellable *cancellable)
{
    g_autoptr(GError) error = NULL;
    if (!secret_service_ensure_session_sync(service, cancellable, &error))
        return classify_error(error);
    const char *algorithm = secret_service_get_session_algorithms(service);
    if (g_strcmp0(algorithm, encrypted_algorithm) != 0)
        return INSECURE_TRANSPORT;
    return OK;
}

/* Unlike libsecret's high-level CreateItem and Delete wrappers, this does not
 * execute a Prompt implicitly. It uses libsecret's negotiated service proxy. */
static GVariant *call_object(SecretService *service, const char *path,
                             const char *interface, const char *method,
                             GVariant *arguments, const GVariantType *type,
                             GCancellable *cancellable, GError **error)
{
    GDBusProxy *proxy = G_DBUS_PROXY(service);
    return g_dbus_connection_call_sync(g_dbus_proxy_get_connection(proxy),
                                       g_dbus_proxy_get_name(proxy), path,
                                       interface, method, arguments, type,
                                       G_DBUS_CALL_FLAGS_NO_AUTO_START, -1,
                                       cancellable, error);
}

static Status finish_without_prompt(SecretService *service, const char *prompt,
                                    GCancellable *cancellable)
{
    if (g_str_equal(prompt, "/"))
        return OK;
    g_autoptr(GVariant) discarded = call_object(service, prompt, "org.freedesktop.Secret.Prompt",
                                                 "Dismiss", NULL, G_VARIANT_TYPE_UNIT,
                                                 cancellable, NULL);
    return LOCKED;
}

static Status create_item(SecretService *service, GHashTable *attributes,
                          SecretValue *secret, GCancellable *cancellable,
                          gboolean *write_dispatched)
{
    g_autoptr(GError) error = NULL;
    g_autoptr(SecretCollection) collection =
        secret_collection_for_alias_sync(service, SECRET_COLLECTION_DEFAULT,
                                         SECRET_COLLECTION_NONE, cancellable, &error);
    if (collection == NULL) {
        Status status = error == NULL ? UNAVAILABLE : classify_error(error);
        return status == MISSING ? UNAVAILABLE : status;
    }
    if (secret_collection_get_locked(collection))
        return LOCKED;
    const char *path = g_dbus_proxy_get_object_path(G_DBUS_PROXY(collection));

    GVariantBuilder properties;
    g_variant_builder_init(&properties, G_VARIANT_TYPE_VARDICT);
    g_variant_builder_add(&properties, "{sv}", "org.freedesktop.Secret.Item.Label",
                          g_variant_new_string("Sidravia"));
    GVariantBuilder exported_attributes;
    g_variant_builder_init(&exported_attributes, G_VARIANT_TYPE("a{ss}"));
    g_variant_builder_add(&exported_attributes, "{ss}", "application", app_id);
    g_variant_builder_add(&exported_attributes, "{ss}", "reference",
                          (const char *) g_hash_table_lookup(attributes, "reference"));
    g_variant_builder_add(&properties, "{sv}", "org.freedesktop.Secret.Item.Attributes",
                          g_variant_builder_end(&exported_attributes));

    GVariant *encoded = secret_service_encode_dbus_secret(service, secret);
    if (encoded == NULL) {
        g_variant_builder_clear(&properties);
        return FAILURE;
    }
    *write_dispatched = TRUE;
    g_autoptr(GVariant) response = call_object(service, path, collection_interface,
                                                "CreateItem",
                                                g_variant_new("(@a{sv}@(oayays)b)",
                                                              g_variant_builder_end(&properties),
                                                              encoded, TRUE),
                                                G_VARIANT_TYPE("(oo)"), cancellable, &error);
    if (response == NULL)
        return classify_error(error);
    const char *created;
    const char *prompt;
    g_variant_get(response, "(&o&o)", &created, &prompt);
    Status status = finish_without_prompt(service, prompt, cancellable);
    if (status == OK && g_str_equal(created, "/"))
        return FAILURE;
    return status;
}

static Status put_item(SecretService *service, const Request *request,
                       GHashTable *attributes, SecretItem *item, GCancellable *cancellable,
                       gboolean *write_dispatched)
{
    Status status = ensure_encrypted_session(service, cancellable);
    if (status != OK)
        return status;
    SecretValue *secret = secret_value_new((const char *) request->secret, (gssize) request->length,
                                            "application/octet-stream");
    if (item == NULL) {
        status = create_item(service, attributes, secret, cancellable, write_dispatched);
    } else {
        g_autoptr(GError) error = NULL;
        *write_dispatched = TRUE;
        if (!secret_item_set_secret_sync(item, secret, cancellable, &error))
            status = classify_error(error);
    }
    secret_value_unref(secret);
    return status;
}

static Status get_item(SecretService *service, SecretItem *item, GHashTable *attributes,
                       GCancellable *cancellable, SecretValue **reply)
{
    Status status = ensure_encrypted_session(service, cancellable);
    if (status != OK)
        return status;
    g_autoptr(GError) error = NULL;
    if (!secret_item_load_secret_sync(item, cancellable, &error) &&
        error != NULL && !no_such_object(error))
        return classify_error(error);
    SecretValue *value = secret_item_get_secret(item);
    if (value == NULL) {
        /* GetSecret may omit a matching item locked between calls. */
        g_autoptr(SecretItem) observed = NULL;
        status = find_item(service, attributes, cancellable, &observed);
        return status == OK ? UNAVAILABLE : status;
    }
    gsize length;
    secret_value_get(value, &length);
    if (length > MAX_SECRET_SIZE) {
        secret_value_unref(value);
        return FAILURE;
    }
    *reply = value;
    return OK;
}

static Status delete_item(SecretService *service, SecretItem *item, GHashTable *attributes,
                          GCancellable *cancellable)
{
    g_autoptr(GError) error = NULL;
    const char *path = g_dbus_proxy_get_object_path(G_DBUS_PROXY(item));
    g_autoptr(GVariant) response = call_object(service, path, item_interface,
                                                "Delete", NULL, G_VARIANT_TYPE("(o)"),
                                                cancellable, &error);
    if (response == NULL) {
        if (!no_such_object(error))
            return classify_error(error);
        g_autoptr(SecretItem) observed = NULL;
        Status status = find_item(service, attributes, cancellable, &observed);
        return status == OK ? UNAVAILABLE : status;
    }
    const char *prompt;
    g_variant_get(response, "(&o)", &prompt);
    return finish_without_prompt(service, prompt, cancellable);
}

static Status unlock_item(SecretService *service, SecretItem *item, GHashTable *attributes,
                          GCancellable *cancellable)
{
    g_autoptr(GError) error = NULL;
    GList object = { .data = item };
    GList *unlocked = NULL;
    gint count = secret_service_unlock_sync(service, &object, cancellable, &unlocked, &error);
    g_list_free_full(unlocked, g_object_unref);
    if (count < 0 || error != NULL)
        return classify_error(error);

    g_autoptr(SecretItem) observed = NULL;
    Status status = find_item(service, attributes, cancellable, &observed);
    if (status == LOCKED && count == 0)
        return CANCELED;
    return status;
}

static GHashTable *request_attributes(const Request *request)
{
    GHashTable *attributes = g_hash_table_new(g_str_hash, g_str_equal);
    g_hash_table_insert(attributes, (gpointer) "application", (gpointer) app_id);
    g_hash_table_insert(attributes, (gpointer) "reference", (gpointer) request->reference);
    return attributes;
}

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
        if (!g_str_equal(changed_interface, collection_interface) &&
            !g_str_equal(changed_interface, item_interface))
            return;
        gboolean locked;
        if (!g_variant_lookup(changed, "Locked", "b", &locked) &&
            !g_strv_contains((const gchar *const *) invalidated, "Locked"))
            return;
    } else if (g_str_equal(interface, service_interface) &&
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

static Status watch_readiness(GDBusConnection *bus, const Request *request,
                              GCancellable *cancellable)
{
    g_autofree char *owner = NULL;
    Status status = get_owner(bus, cancellable, &owner);
    if (status != OK)
        return status;

    g_autoptr(GError) error = NULL;
    g_autoptr(SecretService) service = secret_service_open_sync(SECRET_TYPE_SERVICE, owner,
                                                                SECRET_SERVICE_NONE,
                                                                cancellable, &error);
    if (service == NULL)
        return classify_error(error);
    g_autoptr(GHashTable) attributes = request_attributes(request);
    g_autoptr(SecretItem) item = NULL;
    return find_item(service, attributes, cancellable, &item);
}

static Status watch_wallet(const Request *request, GCancellable *cancellable)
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
        "/org/freedesktop/DBus", provider_name, G_DBUS_SIGNAL_FLAGS_NONE, watch_signal, &watch, NULL);
    guint collection_signal = g_dbus_connection_signal_subscribe(
        bus, provider_name, service_interface, NULL,
        "/org/freedesktop/secrets", NULL, G_DBUS_SIGNAL_FLAGS_NONE, watch_signal, &watch, NULL);
    guint properties_signal = g_dbus_connection_signal_subscribe(
        bus, provider_name, "org.freedesktop.DBus.Properties", "PropertiesChanged",
        NULL, NULL, G_DBUS_SIGNAL_FLAGS_NONE, watch_signal, &watch, NULL);
    gulong closed = g_signal_connect(bus, "closed", G_CALLBACK(watch_bus_closed), &watch);
    attach_source(context, g_cancellable_source_new(cancellable),
                  G_SOURCE_FUNC(watch_canceled), &watch);

    /* Subscribe before checking to cover a change since the caller's read.
     * Checking object metadata never opens a prompt or an encrypted session. */
    Status status = watch_readiness(bus, request, cancellable);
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

static Status handle_request(const Request *request, GCancellable *cancellable,
                             SecretValue **reply, gboolean *write_dispatched)
{
    if (request->operation == WATCH)
        return watch_wallet(request, cancellable);

    g_autoptr(GError) error = NULL;
    g_autoptr(GDBusConnection) bus = g_bus_get_sync(G_BUS_TYPE_SESSION, cancellable, &error);
    if (bus == NULL)
        return UNAVAILABLE;
    g_dbus_connection_set_exit_on_close(bus, FALSE);
    g_autofree char *owner = NULL;
    Status status = discover_provider(bus, cancellable, &owner);
    if (status != OK)
        return status;
    g_autoptr(SecretService) service = secret_service_open_sync(SECRET_TYPE_SERVICE, owner,
                                                                SECRET_SERVICE_NONE,
                                                                cancellable, &error);
    if (service == NULL)
        return classify_error(error);

    g_autoptr(GHashTable) attributes = request_attributes(request);
    g_autoptr(SecretItem) item = NULL;
    status = find_item(service, attributes, cancellable, &item);

    if (request->operation == UNLOCK && status == LOCKED)
        return unlock_item(service, item, attributes, cancellable);
    if (request->operation == PUT && (status == OK || status == MISSING))
        return put_item(service, request, attributes, item, cancellable, write_dispatched);
    if (status != OK)
        return status;
    if (request->operation == GET)
        return get_item(service, item, attributes, cancellable, reply);
    if (request->operation == DELETE)
        return delete_item(service, item, attributes, cancellable);
    return OK;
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
            status = handle_request(&request, cancellable, &reply, &write_dispatched);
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
    gboolean written = write_response(status, status == OK ? reply : NULL);
    if (reply != NULL)
        secret_value_unref(reply);
    return written ? 0 : 1;
}
