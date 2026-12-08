#include <sys/time.h>
#include <time.h>

clock_t clock(void) { return (clock_t)-1; }

time_t time(time_t* tloc) {
  struct timeval tv;
  gettimeofday(&tv, NULL);
  if (tloc != NULL) {
    *tloc = tv.tv_sec;
  }
  return tv.tv_sec;
}
