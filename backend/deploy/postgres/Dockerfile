# Postgres for ATP: the same postgres:17.5-alpine as before, plus pgvector
# (QĐ-20, ADR-002 §2.1) for failure embeddings.
#
# Why not the pgvector/pgvector image: it is Debian (glibc), the volume in
# every existing install was written by Alpine (musl). Text collation
# differs between the two, so swapping images under existing data can leave
# text indexes silently wrong. Building the extension into the same base
# keeps the data files and their collation exactly as they were.
#
# with_llvm=no: no JIT bitcode, so no clang/llvm matching the server's build
# is needed. OPTFLAGS="": no -march=native, the image runs on any x86-64.
FROM postgres:17.5-alpine

ARG PGVECTOR_VERSION=0.8.0

RUN apk add --no-cache --virtual .pgvector-build build-base git \
 && git clone --branch "v${PGVECTOR_VERSION}" --depth 1 https://github.com/pgvector/pgvector.git /tmp/pgvector \
 && make -C /tmp/pgvector OPTFLAGS="" with_llvm=no \
 && make -C /tmp/pgvector install with_llvm=no \
 && rm -rf /tmp/pgvector \
 && apk del .pgvector-build
