#ifndef SIDRAVIA_CREDENTIAL_WALLET_H
#define SIDRAVIA_CREDENTIAL_WALLET_H

#include <gio/gio.h>
#include <libsecret/secret.h>

#include "protocol.h"

#define SECRET_SERVICE_NAME "org.freedesktop.secrets"
#define SECRET_SERVICE_PATH "/org/freedesktop/secrets"
#define SECRET_SERVICE_INTERFACE "org.freedesktop.Secret.Service"
#define SECRET_COLLECTION_INTERFACE "org.freedesktop.Secret.Collection"
#define SECRET_ITEM_INTERFACE "org.freedesktop.Secret.Item"

gboolean configure_session_bus(void);
Status wallet_request(const Request *request, GCancellable *cancellable,
                      SecretValue **reply, gboolean *write_dispatched);
Status wallet_readiness(GDBusConnection *bus, const Request *request,
                        GCancellable *cancellable);
Status watch_wallet(const Request *request, GCancellable *cancellable);

#endif
