# lineward container image. Built by .github/workflows/container.yml from the
# Sigstore-verified release archives; nothing is compiled here.
FROM gcr.io/distroless/static-debian12:nonroot@sha256:afa5c872c891853ca7fcf1f12c3edb23f7eeef36189728842dd51042ff57f7ab

ARG TARGETOS
ARG TARGETARCH
COPY dist/${TARGETOS}_${TARGETARCH}/lineward /usr/local/bin/lineward

LABEL org.opencontainers.image.title="lineward" \
      org.opencontainers.image.description="Find the AI-assisted lines in a pull request, enforce path-scoped human review, and emit in-toto evidence" \
      org.opencontainers.image.source="https://github.com/Breaktroughf1/lineward" \
      org.opencontainers.image.licenses="Apache-2.0"

WORKDIR /src
ENTRYPOINT ["/usr/local/bin/lineward"]
CMD ["--help"]
