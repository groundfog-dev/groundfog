# #862: the Conformance suite's test backend, published with each release
# as docker.io/groundfog/groundfog-echo. The build context is dist-echo/
# after `just echo-dist`:
#
#   docker buildx build --platform linux/amd64,linux/arm64 -f cmd/groundfog-echo/Dockerfile dist-echo
#
# It listens on PORT (8080 by default) and reports the headers named in
# ECHO_HEADERS:
#
#   docker run -e ECHO_HEADERS=x-test,cookie -p 8080:8080 IMAGE
FROM gcr.io/distroless/static-debian13:nonroot@sha256:8ce6dd87e9823c5b48dcfb2c8604714ccb351ce59607327bcc4957448da279b5

ARG TARGETARCH
COPY --chmod=0755 groundfog-echo-linux-${TARGETARCH} /groundfog-echo
# ADR 0105: the licences of what the binary links.
COPY --chmod=0644 THIRD-PARTY-NOTICES.txt /THIRD-PARTY-NOTICES.txt

EXPOSE 8080

ENTRYPOINT ["/groundfog-echo"]
