// SPIKE #253, macOS guest: launchd cannot listen on AF_VSOCK, so this daemon accepts vsock port 22 and relays each
// connection to the guest's own sshd on 127.0.0.1:22. One process per connection, as launchd's sshd is.
#include <arpa/inet.h>
#include <netinet/in.h>
#include <netinet/tcp.h>
#include <signal.h>
#include <stdio.h>
#include <string.h>
#include <sys/socket.h>
#include <sys/vsock.h>
#include <unistd.h>

static char buf[1 << 17];
static void pump(int in, int out) {
    ssize_t n;
    while ((n = read(in, buf, sizeof buf)) > 0)
        for (ssize_t o = 0, w; o < n; o += w)
            if ((w = write(out, buf + o, n - o)) <= 0) return;
}

int main(void) {
    signal(SIGCHLD, SIG_IGN);
    signal(SIGPIPE, SIG_IGN);
    int l = socket(AF_VSOCK, SOCK_STREAM, 0);
    struct sockaddr_vm a = {.svm_len = sizeof a, .svm_family = AF_VSOCK, .svm_port = 22, .svm_cid = VMADDR_CID_ANY};
    if (l < 0 || bind(l, (struct sockaddr *)&a, sizeof a) || listen(l, 64)) { perror("vsock 22"); return 1; }
    for (;;) {
        struct sockaddr_vm p;
        socklen_t n = sizeof p;
        int c = accept(l, (struct sockaddr *)&p, &n);
        if (c < 0) continue;
        if (p.svm_cid != VMADDR_CID_HOST || fork()) { close(c); continue; }
        close(l);
        signal(SIGCHLD, SIG_DFL);
        int t = socket(AF_INET, SOCK_STREAM, 0), on = 1;
        struct sockaddr_in in = {.sin_len = sizeof in, .sin_family = AF_INET, .sin_port = htons(22)};
        in.sin_addr.s_addr = htonl(INADDR_LOOPBACK);
        if (connect(t, (struct sockaddr *)&in, sizeof in)) _exit(1);
        setsockopt(t, IPPROTO_TCP, TCP_NODELAY, &on, sizeof on);
        if (fork() == 0) { pump(c, t); shutdown(t, SHUT_WR); _exit(0); }
        pump(t, c);
        shutdown(c, SHUT_WR);
        _exit(0);
    }
}
