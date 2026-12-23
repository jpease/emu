// SPIKE #253: ssh's ProxyCommand. Takes a connected descriptor from emu-vm's Unix socket (SCM_RIGHTS).
//   vsock-connect SOCK          with -o ProxyUseFdpass=yes: pass the descriptor on to ssh over stdout and exit
//   vsock-connect --copy SOCK   without: relay stdin/stdout through this process, as a relay in emu-vm would
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/socket.h>
#include <sys/un.h>
#include <sys/wait.h>
#include <unistd.h>

static int xfer(int sock, int *fd, int send) {
    char b = 0;
    struct iovec iov = {&b, 1};
    union { struct cmsghdr h; char buf[CMSG_SPACE(sizeof(int))]; } u;
    memset(&u, 0, sizeof u);
    struct msghdr m = {.msg_iov = &iov, .msg_iovlen = 1, .msg_control = u.buf, .msg_controllen = sizeof u.buf};
    if (send) {
        u.h.cmsg_level = SOL_SOCKET, u.h.cmsg_type = SCM_RIGHTS, u.h.cmsg_len = CMSG_LEN(sizeof(int));
        memcpy(CMSG_DATA(&u.h), fd, sizeof(int));
        return sendmsg(sock, &m, 0) == 1 ? 0 : -1;
    }
    if (recvmsg(sock, &m, 0) != 1) return -1;
    struct cmsghdr *c = CMSG_FIRSTHDR(&m);
    if (!c || c->cmsg_type != SCM_RIGHTS) return -1;
    memcpy(fd, CMSG_DATA(c), sizeof(int));
    return 0;
}

static void pump(int in, int out) {
    static char buf[1 << 17];
    ssize_t n;
    while ((n = read(in, buf, sizeof buf)) > 0)
        for (ssize_t o = 0, w; o < n; o += w)
            if ((w = write(out, buf + o, n - o)) <= 0) return;
}

int main(int argc, char **argv) {
    int copy = argc == 3 && !strcmp(argv[1], "--copy"), fd = -1;
    const char *path = argv[argc - 1];
    struct sockaddr_un a = {.sun_family = AF_UNIX};
    if (argc < 2 || strlen(path) >= sizeof a.sun_path) return 2;
    strcpy(a.sun_path, path);
    int s = socket(AF_UNIX, SOCK_STREAM, 0);
    if (connect(s, (struct sockaddr *)&a, sizeof a) || xfer(s, &fd, 0)) {
        fprintf(stderr, "vsock-connect: no connection to the guest through %s\n", path);
        return 1;
    }
    if (!copy) {
        // ssh closes its end once it has the descriptor, then waits for this process: only then may the references held
        // here and in emu-vm (until s closes) go.
        char b;
        if (xfer(1, &fd, 1)) return 1;
        while (read(1, &b, 1) > 0) {}
        return 0;
    }
    close(s);
    pid_t up = fork();
    if (up == 0) { pump(0, fd); shutdown(fd, SHUT_WR); _exit(0); }
    pump(fd, 1);
    return 0;
}
