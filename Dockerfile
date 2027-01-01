# syntax=docker/dockerfile:1
FROM golang:1.27-alpine AS builder
RUN apk add --no-cache git ca-certificates
WORKDIR /src
COPY script/desuwa.rev ./script/
# Mount a read-only repository token for this step only.
RUN --mount=type=secret,id=desuwa_read_token,required=true \
    set -eu && sha="$(cat script/desuwa.rev)" && echo "$sha" | grep -Eq '^[a-f0-9]{40}$' && \
    git init -q /core && git -C /core remote add origin https://github.com/DesuwaDev/Desuwa-Core.git && \
    auth="$(printf 'x-access-token:%s' "$(cat /run/secrets/desuwa_read_token)" | base64 | tr -d '\n')" && \
    GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=http.https://github.com/.extraheader GIT_CONFIG_VALUE_0="Authorization: Basic $auth" \
    git -C /core fetch --no-tags --depth=1 origin "$sha" && git -C /core checkout --detach FETCH_HEAD
COPY . .
ARG VERSION=development
RUN mkdir /out && VERSION="$VERSION" sh script/build-desuwa.sh /core build -o /out/V2bX

FROM alpine
RUN apk add --no-cache tzdata ca-certificates && cp /usr/share/zoneinfo/Asia/Shanghai /etc/localtime && mkdir /etc/V2bX
COPY --from=builder --chmod=755 /out/V2bX /usr/local/bin/V2bX
ENTRYPOINT ["V2bX","server","--config","/etc/V2bX/config.json"]
