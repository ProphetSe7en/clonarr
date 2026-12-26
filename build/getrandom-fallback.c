/*
 * getrandom-fallback.c
 *
 * Some NAS kernels (for example Linux 3.10 on older Synology models) do not
 * have the getrandom() system call. git in this image asks for random bytes
 * with getrandom() when it creates temporary files, and stops with
 * "unable to get random bytes" when the call is missing.
 *
 * This small library is loaded into git with LD_PRELOAD, and only on kernels
 * where clonarr finds the call missing at startup. It tries the real system
 * call first and reads /dev/urandom only when the kernel answers ENOSYS (no
 * such call).
 */
#define _GNU_SOURCE
#include <errno.h>
#include <fcntl.h>
#include <stddef.h>
#include <sys/syscall.h>
#include <sys/types.h>
#include <unistd.h>

static ssize_t from_urandom(void *buf, size_t len)
{
	int fd = open("/dev/urandom", O_RDONLY | O_CLOEXEC);
	size_t got = 0;

	if (fd < 0)
		return -1;
	while (got < len) {
		ssize_t n = read(fd, (char *)buf + got, len - got);
		if (n < 0 && errno == EINTR)
			continue;
		if (n <= 0) {
			close(fd);
			errno = EIO;
			return -1;
		}
		got += (size_t)n;
	}
	close(fd);
	return (ssize_t)got;
}

ssize_t getrandom(void *buf, size_t len, unsigned flags)
{
	long r = syscall(SYS_getrandom, buf, len, flags);

	if (r >= 0 || errno != ENOSYS)
		return r;
	return from_urandom(buf, len);
}

int getentropy(void *buf, size_t len)
{
	if (len > 256) {
		errno = EIO;
		return -1;
	}
	while (len > 0) {
		ssize_t n = getrandom(buf, len, 0);
		if (n < 0) {
			if (errno == EINTR)
				continue;
			return -1;
		}
		buf = (char *)buf + n;
		len -= (size_t)n;
	}
	return 0;
}
