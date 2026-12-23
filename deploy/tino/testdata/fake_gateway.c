#include <arpa/inet.h>
#include <netinet/in.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/socket.h>
#include <unistd.h>

#ifndef BUILD_SHA
#error BUILD_SHA required
#endif
#ifndef RELEASE_TAG
#error RELEASE_TAG required
#endif

int main(void) {
    const char *db = getenv("DB_PATH"), *port = getenv("PORT"), *fail = getenv("FAIL_MARKER");
    if (!db || !port || !fail) return 2;
    FILE *database = fopen(db, "rb");
    if (!database) return 3;
    int server = socket(AF_INET, SOCK_STREAM, 0);
    int reuse = 1;
    setsockopt(server, SOL_SOCKET, SO_REUSEADDR, &reuse, sizeof(reuse));
    struct sockaddr_in address = {.sin_family = AF_INET, .sin_port = htons(atoi(port))};
    address.sin_addr.s_addr = htonl(INADDR_LOOPBACK);
    if (bind(server, (struct sockaddr *)&address, sizeof(address)) || listen(server, 8)) return 4;
    for (;;) {
        int client = accept(server, NULL, NULL);
        if (client < 0) continue;
        char request[2048] = {0};
        ssize_t n = read(client, request, sizeof(request) - 1);
        if (n > 0) {
            const char *status = "200 OK", *body = "{}";
            if (strncmp(request, "GET /health ", 12) == 0) {
                body = access(fail, F_OK) == 0 && strcmp(RELEASE_TAG, "v0.6.2") == 0
                    ? "{\"status\":\"failed\"}" : "{\"status\":\"ok\"}";
            } else if (strncmp(request, "GET /api/version ", 17) == 0) {
                body = "{\"buildSha\":\"" BUILD_SHA "\",\"releaseTag\":\"" RELEASE_TAG "\"}";
            } else if (strncmp(request, "GET /v1/models ", 15) == 0) {
                status = "401 Unauthorized";
            }
            char response[4096];
            int length = snprintf(response, sizeof(response),
                "HTTP/1.1 %s\r\nContent-Type: application/json\r\nContent-Length: %zu\r\nConnection: close\r\n\r\n%s",
                status, strlen(body), body);
            if (length > 0) write(client, response, length);
        }
        close(client);
    }
}
