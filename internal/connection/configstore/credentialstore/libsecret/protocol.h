#ifndef SIDRAVIA_CREDENTIAL_PROTOCOL_H
#define SIDRAVIA_CREDENTIAL_PROTOCOL_H

#include <glib.h>
#include <stdint.h>

/* Private stdio protocol with the Go credential store. Each process handles one
 * bounded frame. No account or secret is accepted on the command line. */
enum {
    REFERENCE_SIZE = 32,
    MAX_SECRET_SIZE = 2560,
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

gboolean read_request(Request *request);
gboolean write_response(Status status, const char *bytes, size_t length);

#endif
