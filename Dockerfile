# syntax=docker/dockerfile:1

FROM mcr.microsoft.com/dotnet/sdk:10.0@sha256:aff8e56307cc2389d1b07d60a2d9512402361d445be6e24630e1edf89ae50bcd AS build
WORKDIR /src

COPY Directory.Build.props .
COPY src/Raider.Web/Raider.Web.csproj src/Raider.Web/
RUN dotnet restore src/Raider.Web/Raider.Web.csproj --runtime linux-x64

COPY src/Raider.Web/ src/Raider.Web/
RUN dotnet publish src/Raider.Web/Raider.Web.csproj \
    --configuration Release \
    --runtime linux-x64 \
    --no-self-contained \
    --no-restore \
    --output /app/publish \
    /p:UseAppHost=false \
    /p:DebugType=None \
    /p:DebugSymbols=false \
    && rm -f /app/publish/appsettings.Development.json /app/publish/web.config \
    && mkdir -p /app/data

FROM mcr.microsoft.com/dotnet/aspnet:10.0-noble-chiseled@sha256:2721816bf06e13da5a162a9e3ee759ae475697f75730e25cca647976034896e0 AS final
WORKDIR /app

ENV ASPNETCORE_HTTP_PORTS=8080 \
    DOTNET_EnableDiagnostics=0

COPY --from=build /app/publish .
COPY --from=build --chown=app:app /app/data /data

USER app
EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=5s --start-period=15s --retries=3 \
    CMD ["dotnet", "Raider.Web.dll", "--healthcheck", "http://127.0.0.1:8080/health/live"]

ENTRYPOINT ["dotnet", "Raider.Web.dll"]
