/* Creating an item without automatically opening a prompt uses libsecret's
 * D-Bus secret encoder. The process never implements the cipher itself. */
#define SECRET_API_SUBJECT_TO_CHANGE

#include "wallet.h"

#include <string.h>

static const char app_id[] = "io.github.CaelestisAstesia.Sidravia";
static const char encrypted_algorithm[] = "dh-ietf1024-sha256-aes128-cbc-pkcs7";

gboolean configure_session_bus(void)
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
                                            g_variant_new("(s)", SECRET_SERVICE_NAME),
                                            G_VARIANT_TYPE("(s)"), cancellable, &error);
    if (response == NULL) {
        if (g_error_matches(error, G_DBUS_ERROR, G_DBUS_ERROR_NAME_HAS_NO_OWNER))
            return NO_PROVIDER;
        return classify_error(error);
    }
    g_variant_get(response, "(s)", owner);
    return OK;
}

/* A healthy user bus with no discoverable provider is only an observation.
 * Whether there is a previously configured wallet is decided by the caller. */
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
    if (g_strv_contains((const gchar *const *) names, SECRET_SERVICE_NAME)) {
        g_autoptr(GVariant) started = bus_call(bus, "StartServiceByName",
                                                g_variant_new("(su)", SECRET_SERVICE_NAME, 0u),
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
    g_autoptr(GVariant) response = call_object(service, path, SECRET_COLLECTION_INTERFACE,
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
    g_autoptr(GVariant) response = call_object(service, path, SECRET_ITEM_INTERFACE,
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

Status wallet_readiness(GDBusConnection *bus, const Request *request,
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

Status wallet_request(const Request *request, GCancellable *cancellable,
                             SecretValue **reply, gboolean *write_dispatched)
{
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
