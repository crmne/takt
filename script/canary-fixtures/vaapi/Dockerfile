# Takt's canary VA-API probe: vainfo with Mesa's VA-API drivers (radeonsi
# for AMD) and Intel's (x86 only), run as the job's non-root user on the
# render nodes Takt passes in for --feature vaapi.
FROM alpine:3.24
RUN apk add --no-cache libva-utils mesa-va-gallium \
 && if [ "$(uname -m)" = x86_64 ]; then apk add --no-cache intel-media-driver; fi
