#include "protocol.h"

#include <errno.h>
#include <string.h>
#include <unistd.h>

enum {
    HEADER_SIZE = 10,
    VERSION = 1,
};

static const uint8_t magic[] = { 'S', 'V', 'C', 'R' };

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

gboolean read_request(Request *request)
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

gboolean write_response(Status status, const char *bytes, size_t length)
{
    uint8_t header[HEADER_SIZE] = {
        'S', 'V', 'C', 'R', VERSION, (uint8_t) status, 0, 0,
        (uint8_t) (length >> 8), (uint8_t) length,
    };
    return write_exact(header, sizeof(header)) && write_exact(bytes, length);
}
