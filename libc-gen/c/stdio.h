#pragma once

#include <stdarg.h>
#include <stddef.h>

typedef void FILE;

#define stdin (FILE*)(0)
#define stdout (FILE*)(1)
#define stderr (FILE*)(2)

#undef SEEK_SET
#undef SEEK_CUR
#undef SEEK_END
#define SEEK_SET 0
#define SEEK_CUR 1
#define SEEK_END 2

int printf(const char* restrict, ...);
int fprintf(FILE* restrict, const char* restrict, ...);
int sprintf(char* restrict, const char* restrict, ...);
int snprintf(char* restrict, size_t, const char* restrict, ...);
int vprintf(const char* restrict, va_list);
int vfprintf(FILE* restrict, const char* restrict, va_list);
int vsprintf(char* restrict, const char* restrict, va_list);
int vsnprintf(char* restrict, size_t, const char* restrict, va_list);

int putchar(int);
int puts(const char*);

FILE* fdopen(int, const char*);
FILE* fopen(const char*, const char*);
int fclose(FILE*);
int fputc(int, FILE*);
int fputs(const char* restrict, FILE* restrict);
size_t fread(void* restrict, size_t, size_t, FILE* restrict);
size_t fwrite(const void* restrict, size_t, size_t, FILE* restrict);
int fseek(FILE*, long, int);
int fflush(FILE*);
long ftell(FILE*);
void rewind(FILE*);
