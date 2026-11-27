# Portable minimal runtime. Build from the staged context produced by
# scripts/docker-example.sh; only production files and the app enter it.
FROM scratch
WORKDIR /app
COPY --chmod=0555 server /app/server
COPY configs/base/ /app/configs/base/
COPY configs/production/ /app/configs/production/
COPY LICENSE /app/LICENSE
COPY licenses/ /app/licenses/
ENV FORGE_ENV=production GIN_MODE=release FORGE_SERVER_ADDR=0.0.0.0:8080
USER 65532:65532
EXPOSE 8080
ENTRYPOINT ["/app/server"]
