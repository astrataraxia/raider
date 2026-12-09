// Raider 생존 상태 엔드포인트의 HTTP 계약을 검증한다.
using System.Net;
using System.Net.Http.Json;
using Microsoft.AspNetCore.Mvc.Testing;
using Microsoft.Extensions.DependencyInjection;
using Raider.Web.Chzzk;
using Raider.Web.Collection;
using Raider.Web.Live;
using Raider.Web.Soop;
using Raider.Web.Status;

namespace Raider.Web.Tests;

public sealed class HealthEndpointTests : IDisposable
{
    private readonly WebApplicationFactory<Program> application;
    private readonly HttpClient client;

    public HealthEndpointTests()
    {
        application = new TestApplicationFactory();
        client = application.CreateClient();
    }

    [Fact]
    public async Task LiveHealthReturnsOk()
    {
        using var response = await client.GetAsync("/health/live", CancellationToken.None);
        var payload = await response.Content.ReadFromJsonAsync<HealthPayload>(CancellationToken.None);

        Assert.Equal(HttpStatusCode.OK, response.StatusCode);
        Assert.Equal("no-store", response.Headers.CacheControl?.ToString());
        Assert.NotNull(payload);
        Assert.Equal("Healthy", payload.Status);
        Assert.Equal("Healthy", payload.Checks["process"].Status);
        Assert.Equal("Healthy", payload.Checks["store"].Status);
    }

    [Fact]
    public async Task ReadyHealthChangesAfterBothPlatformsAttemptCollection()
    {
        using var before = await client.GetAsync("/health/ready", CancellationToken.None);
        var beforePayload = await before.Content.ReadFromJsonAsync<HealthPayload>(CancellationToken.None);
        var snapshots = application.Services.GetRequiredService<SnapshotStore>();

        snapshots.ApplyFailure(Platform.Chzzk, new PlatformError(PlatformErrorKind.Configuration), DateTimeOffset.UtcNow);
        snapshots.ApplyFailure(Platform.Soop, new PlatformError(PlatformErrorKind.Contract), DateTimeOffset.UtcNow.AddTicks(1));

        using var after = await client.GetAsync("/health/ready", CancellationToken.None);
        var afterPayload = await after.Content.ReadFromJsonAsync<HealthPayload>(CancellationToken.None);

        Assert.Equal(HttpStatusCode.ServiceUnavailable, before.StatusCode);
        Assert.Equal("Unhealthy", beforePayload?.Status);
        Assert.Equal("Unhealthy", beforePayload?.Checks["snapshots"].Status);
        Assert.Equal(HttpStatusCode.OK, after.StatusCode);
        Assert.Equal("Healthy", afterPayload?.Status);
        Assert.Equal("Healthy", afterPayload?.Checks["snapshots"].Status);
    }

    [Fact]
    public async Task HealthCheckProbeReturnsZeroForHealthyAndOneForUnhealthy()
    {
        using var handler = application.Server.CreateHandler();

        var liveExitCode = await ContainerCommands.RunHealthCheckAsync("http://localhost/health/live", handler);
        var readyBeforeExitCode = await ContainerCommands.RunHealthCheckAsync("http://localhost/health/ready", handler);

        Assert.Equal(0, liveExitCode);
        Assert.Equal(1, readyBeforeExitCode);
    }

    [Fact]
    public async Task RefreshStatusChangesSnapshotVersionWhenSnapshotChanges()
    {
        var snapshots = application.Services.GetRequiredService<SnapshotStore>();
        var before = await client.GetFromJsonAsync<RefreshStatus>("/api/refresh/status");

        snapshots.ApplySuccess(Platform.Chzzk, [], DateTimeOffset.UtcNow, TimeSpan.FromMilliseconds(1234));
        var after = await client.GetFromJsonAsync<RefreshStatus>("/api/refresh/status");

        Assert.NotNull(before);
        Assert.NotNull(after);
        Assert.NotEqual(before.SnapshotVersion, after.SnapshotVersion);
        var chzzk = Assert.Single(after.Platforms, platform => platform.Platform == "Chzzk");
        Assert.Equal("Success", chzzk.Result);
        Assert.Equal(1234, chzzk.DurationMs);
        Assert.Null(chzzk.ErrorKind);
    }

    [Fact]
    public async Task RefreshStatusExposesSafeFailureDiagnostics()
    {
        var snapshots = application.Services.GetRequiredService<SnapshotStore>();

        snapshots.ApplyFailure(
            Platform.Soop,
            new PlatformError(PlatformErrorKind.Timeout),
            DateTimeOffset.UtcNow,
            TimeSpan.FromMilliseconds(2500));
        var status = await client.GetFromJsonAsync<RefreshStatus>("/api/refresh/status");

        Assert.NotNull(status);
        var soop = Assert.Single(status.Platforms, platform => platform.Platform == "Soop");
        Assert.Equal("Failure", soop.Result);
        Assert.Equal(2500, soop.DurationMs);
        Assert.Equal("Timeout", soop.ErrorKind);
    }

    [Fact]
    public void PlatformHttpClientsRelyOnTheCollectionTimeout()
    {
        var factory = application.Services.GetRequiredService<IHttpClientFactory>();

        var chzzk = factory.CreateClient(nameof(ChzzkClient));
        var soop = factory.CreateClient(nameof(SoopClient));

        Assert.Equal(Timeout.InfiniteTimeSpan, chzzk.Timeout);
        Assert.Equal(Timeout.InfiniteTimeSpan, soop.Timeout);
    }

    public void Dispose()
    {
        client.Dispose();
        application.Dispose();
    }

    private sealed record RefreshStatus(bool IsRefreshing, string SnapshotVersion, IReadOnlyList<PlatformStatus> Platforms);

    private sealed record PlatformStatus(string Platform, string Result, double? DurationMs, string? ErrorKind);

    private sealed record HealthPayload(string Status, Dictionary<string, HealthEntry> Checks);

    private sealed record HealthEntry(string Status, double DurationMs);
}
