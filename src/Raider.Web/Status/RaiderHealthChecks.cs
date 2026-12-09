// 컨테이너 생존(live) 및 준비(ready) 헬스 체크와 응답 형식을 제공한다.
using System.Text.Json;
using Microsoft.AspNetCore.Diagnostics.HealthChecks;
using Microsoft.EntityFrameworkCore;
using Microsoft.Extensions.Diagnostics.HealthChecks;
using Raider.Web.Collection;
using Raider.Web.Favorites;

namespace Raider.Web.Status;

public static class RaiderHealthChecks
{
    public const string LiveTag = "live";
    public const string ReadyTag = "ready";

    private static readonly JsonSerializerOptions JsonOptions = new(JsonSerializerDefaults.Web);

    public static IHealthChecksBuilder AddRaiderHealthChecks(this IHealthChecksBuilder builder)
    {
        return builder
            .AddCheck<ProcessHealthCheck>("process", tags: [LiveTag, ReadyTag])
            .AddCheck<StoreHealthCheck>("store", tags: [LiveTag, ReadyTag])
            .AddCheck<SnapshotHealthCheck>("snapshots", tags: [ReadyTag]);
    }

    public static HealthCheckOptions CreateOptions(string tag)
    {
        return new HealthCheckOptions
        {
            Predicate = registration => registration.Tags.Contains(tag),
            AllowCachingResponses = false,
            ResponseWriter = WriteJsonResponseAsync,
        };
    }

    private static Task WriteJsonResponseAsync(HttpContext context, HealthReport report)
    {
        context.Response.Headers.CacheControl = "no-store";
        context.Response.ContentType = "application/json; charset=utf-8";

        var checks = new Dictionary<string, HealthCheckEntryPayload>(report.Entries.Count, StringComparer.Ordinal);
        foreach (var (name, entry) in report.Entries)
        {
            checks[name] = new HealthCheckEntryPayload(
                entry.Status.ToString(),
                Math.Round(entry.Duration.TotalMilliseconds, 1));
        }

        var payload = new HealthReportPayload(report.Status.ToString(), checks);
        return context.Response.WriteAsync(JsonSerializer.Serialize(payload, JsonOptions), context.RequestAborted);
    }

    private sealed record HealthReportPayload(
        string Status,
        IReadOnlyDictionary<string, HealthCheckEntryPayload> Checks);

    private sealed record HealthCheckEntryPayload(
        string Status,
        double DurationMs);

    private sealed class ProcessHealthCheck(IHostApplicationLifetime lifetime) : IHealthCheck
    {
        public Task<HealthCheckResult> CheckHealthAsync(
            HealthCheckContext context,
            CancellationToken cancellationToken = default)
        {
            return Task.FromResult(
                lifetime.ApplicationStopping.IsCancellationRequested
                    ? HealthCheckResult.Unhealthy("Application is stopping.")
                    : HealthCheckResult.Healthy());
        }
    }

    private sealed class StoreHealthCheck(
        StoreGate storeGate,
        IDbContextFactory<FavoriteDbContext> dbContextFactory) : IHealthCheck
    {
        public async Task<HealthCheckResult> CheckHealthAsync(
            HealthCheckContext context,
            CancellationToken cancellationToken = default)
        {
            if (!storeGate.IsReady)
            {
                return HealthCheckResult.Unhealthy("Store is not initialized.");
            }

            try
            {
                using var timeoutCts = CancellationTokenSource.CreateLinkedTokenSource(cancellationToken);
                timeoutCts.CancelAfter(TimeSpan.FromSeconds(2));

                await using var db = await dbContextFactory.CreateDbContextAsync(timeoutCts.Token);
                await using var connection = db.Database.GetDbConnection();
                await connection.OpenAsync(timeoutCts.Token);

                await using var command = connection.CreateCommand();
                command.CommandText = "SELECT 1;";
                _ = await command.ExecuteScalarAsync(timeoutCts.Token);

                return HealthCheckResult.Healthy();
            }
            catch (Exception)
            {
                return HealthCheckResult.Unhealthy("Store check failed.");
            }
        }
    }

    private sealed class SnapshotHealthCheck(SnapshotStore snapshots) : IHealthCheck
    {
        public Task<HealthCheckResult> CheckHealthAsync(
            HealthCheckContext context,
            CancellationToken cancellationToken = default)
        {
            return Task.FromResult(
                snapshots.Current.IsReady
                    ? HealthCheckResult.Healthy()
                    : HealthCheckResult.Unhealthy("Initial platform collection is pending."));
        }
    }
}
