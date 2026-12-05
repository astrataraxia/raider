// 즐겨찾기 CHZZK 라이브만 채팅 집계 대상으로 삼는 계약을 검증한다.
using Microsoft.Extensions.Logging.Abstractions;
using Microsoft.Extensions.Options;
using Raider.Web.Collection;
using Raider.Web.Favorites;
using Raider.Web.Live;
using Raider.Web.Recap;

namespace Raider.Web.Tests.Recap;

public sealed class ChzzkChatWorkerTests : IDisposable
{
    private readonly string directory = Path.Combine(Path.GetTempPath(), $"raider-chat-worker-{Guid.NewGuid():N}");

    [Fact]
    public async Task ObserveRecordsBroadcastDayOnlyForLiveChzzkFavorites()
    {
        var (worker, store, now) = await CreateWorkerAsync(
            [new Favorite(Platform.Chzzk, "channel-alpha", "Alpha"), new Favorite(Platform.Soop, "channel-soop", "Soop")],
            [
                Stream("alpha", Platform.Chzzk),
                Stream("beta", Platform.Chzzk),
                Stream("soop", Platform.Soop),
            ]);

        await worker.ObserveLiveFavoritesAsync(CancellationToken.None);

        var day = SeoulCalendar.DateFrom(now);
        Assert.Equal(day, Assert.Single(await store.ListBroadcastDaysAsync("channel-alpha", CancellationToken.None)));
        Assert.Empty(await store.ListBroadcastDaysAsync("channel-beta", CancellationToken.None));
        Assert.Empty(await store.ListBroadcastDaysAsync("channel-soop", CancellationToken.None));
    }

    [Fact]
    public async Task IngestAddsSenderCountAndDropsMessageText()
    {
        var (worker, store, _) = await CreateWorkerAsync(
            [new Favorite(Platform.Chzzk, "channel-alpha", "Alpha")],
            [Stream("alpha", Platform.Chzzk)]);
        await store.RegisterTrackedViewerAsync("me", CancellationToken.None);
        await store.RegisterTrackedViewerAsync("other", CancellationToken.None);

        await worker.IngestFrameAsync(
            "channel-alpha",
            """{"cmd":93101,"bdy":[{"uid":"me","msg":"do-not-store","msgTime":1},{"uid":"me","msg":"also-dropped","msgTime":2},{"uid":"other","msg":"nope","msgTime":3}]}""",
            CancellationToken.None);
        await worker.IngestFrameAsync(
            "channel-alpha",
            """{"cmd":93101,"bdy":[{"uid":"me","msg":"third","msgTime":4}]}""",
            CancellationToken.None);

        Assert.Empty(await store.ListViewerDaysAsync("me", CancellationToken.None));

        await worker.FlushPendingChatsAsync(CancellationToken.None);

        var mine = Assert.Single(await store.ListViewerDaysAsync("me", CancellationToken.None));
        var other = Assert.Single(await store.ListViewerDaysAsync("other", CancellationToken.None));
        Assert.Equal("channel-alpha", mine.ChannelId);
        Assert.Equal(3, mine.Count);
        Assert.Equal(1, other.Count);
    }

    [Fact]
    public async Task FlushClearsPendingAndRecordsSuccess()
    {
        var (worker, store, _) = await CreateWorkerAsync(
            [new Favorite(Platform.Chzzk, "channel-alpha", "Alpha")],
            [Stream("alpha", Platform.Chzzk)]);
        await store.RegisterTrackedViewerAsync("me", CancellationToken.None);

        Assert.False(worker.ReadActivity().Enabled);
        Assert.Equal(0, worker.ReadActivity().PendingCount);
        Assert.Null(worker.ReadActivity().LastFlushSucceeded);

        await worker.IngestFrameAsync(
            "channel-alpha",
            """{"cmd":93101,"bdy":[{"uid":"me","msg":"one","msgTime":1},{"uid":"me","msg":"two","msgTime":2}]}""",
            CancellationToken.None);
        Assert.Equal(2, worker.ReadActivity().PendingCount);

        await worker.FlushPendingChatsAsync(CancellationToken.None);

        var activity = worker.ReadActivity();
        Assert.Equal(0, activity.PendingCount);
        Assert.True(activity.LastFlushSucceeded);
        Assert.NotNull(activity.LastFlushAt);
    }

    [Fact]
    public async Task IngestIgnoresUntrackedViewersByDefault()
    {
        var (worker, store, _) = await CreateWorkerAsync(
            [new Favorite(Platform.Chzzk, "channel-alpha", "Alpha")],
            [Stream("alpha", Platform.Chzzk)]);
        await store.RegisterTrackedViewerAsync("me", CancellationToken.None);

        await worker.IngestFrameAsync(
            "channel-alpha",
            """{"cmd":93101,"bdy":[{"uid":"me","msg":"mine","msgTime":1},{"uid":"stranger","msg":"ignore","msgTime":2}]}""",
            CancellationToken.None);

        Assert.Equal(1, worker.ReadActivity().PendingCount);
        await worker.FlushPendingChatsAsync(CancellationToken.None);

        Assert.Equal(1, Assert.Single(await store.ListViewerDaysAsync("me", CancellationToken.None)).Count);
        Assert.Empty(await store.ListViewerDaysAsync("stranger", CancellationToken.None));
    }

    [Fact]
    public async Task PruneIsNoOpWhenRetentionDaysIsUnset()
    {
        var (worker, store, _) = await CreateWorkerAsync(
            [new Favorite(Platform.Chzzk, "channel-alpha", "Alpha")],
            [Stream("alpha", Platform.Chzzk)]);

        await store.AddChatAsync("channel-alpha", "me", new DateOnly(2020, 1, 1), CancellationToken.None);

        var deleted = await worker.PruneExpiredChatsIfDueAsync(CancellationToken.None);

        Assert.Equal(0, deleted);
        Assert.Single(await store.ListViewerDaysAsync("me", CancellationToken.None));
    }

    [Fact]
    public async Task PruneDeletesExpiredRowsOncePerDayWhenRetentionDaysIsConfigured()
    {
        var (worker, store, now) = await CreateWorkerAsync(
            [new Favorite(Platform.Chzzk, "channel-alpha", "Alpha")],
            [Stream("alpha", Platform.Chzzk)],
            retentionDays: 30);

        var today = SeoulCalendar.DateFrom(now);
        await store.AddChatAsync("channel-alpha", "me", today.AddDays(-40), CancellationToken.None);
        await store.AddChatAsync("channel-alpha", "me", today.AddDays(-5), CancellationToken.None);

        var firstDeleted = await worker.PruneExpiredChatsIfDueAsync(CancellationToken.None);
        var secondDeleted = await worker.PruneExpiredChatsIfDueAsync(CancellationToken.None);

        Assert.Equal(1, firstDeleted);
        Assert.Equal(0, secondDeleted);
        var remaining = Assert.Single(await store.ListViewerDaysAsync("me", CancellationToken.None));
        Assert.Equal(today.AddDays(-5), remaining.Date);
    }

    [Fact]
    public async Task IngestFiltersToAllowedSenderIdsWhenConfigured()
    {
        var (worker, store, _) = await CreateWorkerAsync(
            [new Favorite(Platform.Chzzk, "channel-alpha", "Alpha")],
            [Stream("alpha", Platform.Chzzk)],
            allowedSenderIds: "me, friend");

        await worker.IngestFrameAsync(
            "channel-alpha",
            """{"cmd":93101,"bdy":[{"uid":"me","msg":"hi","msgTime":1},{"uid":"other","msg":"skip","msgTime":2},{"uid":"friend","msg":"yo","msgTime":3}]}""",
            CancellationToken.None);

        await worker.FlushPendingChatsAsync(CancellationToken.None);

        Assert.Equal(1, Assert.Single(await store.ListViewerDaysAsync("me", CancellationToken.None)).Count);
        Assert.Equal(1, Assert.Single(await store.ListViewerDaysAsync("friend", CancellationToken.None)).Count);
        Assert.Empty(await store.ListViewerDaysAsync("other", CancellationToken.None));
    }

    public void Dispose()
    {
        if (Directory.Exists(directory))
        {
            Directory.Delete(directory, true);
        }
    }

    private async Task<(ChzzkChatWorker Worker, ChatCountStore Store, DateTimeOffset Now)> CreateWorkerAsync(
        Favorite[] saved,
        LiveStream[] live,
        int? retentionDays = null,
        string? allowedSenderIds = null)
    {
        Directory.CreateDirectory(directory);
        var path = Path.Combine(directory, "raider.db");
        var favoriteStore = new FavoriteStore(path);
        await favoriteStore.InitializeAsync(CancellationToken.None);
        foreach (var favorite in saved)
        {
            await favoriteStore.UpsertAsync(favorite, CancellationToken.None);
        }

        var chatStore = new ChatCountStore(path);
        await chatStore.InitializeAsync(CancellationToken.None);
        var snapshots = new SnapshotStore([Platform.Chzzk, Platform.Soop]);
        var now = DateTimeOffset.Parse("2026-09-18T12:00:00+09:00");
        snapshots.ApplySuccess(Platform.Chzzk, [.. live.Where(stream => stream.Platform == Platform.Chzzk)], now);
        snapshots.ApplySuccess(Platform.Soop, [.. live.Where(stream => stream.Platform == Platform.Soop)], now.AddTicks(1));
        var worker = new ChzzkChatWorker(
            chatStore,
            favoriteStore,
            snapshots,
            new ChzzkChatAccess(new HttpClient(new ClosedHandler())),
            TimeProvider.System,
            Options.Create(new ChatOptions
            {
                Enabled = false,
                RetentionDays = retentionDays,
                AllowedSenderIds = allowedSenderIds,
            }),
            NullLogger<ChzzkChatWorker>.Instance);
        return (worker, chatStore, DateTimeOffset.UtcNow);
    }

    private static LiveStream Stream(string id, Platform platform)
        => LiveStream.Create(
            platform,
            id,
            $"channel-{id}",
            id,
            "Live",
            1,
            "https://example.invalid/t.jpg",
            $"https://example.invalid/{id}",
            [],
            DateTimeOffset.UtcNow);

    private sealed class ClosedHandler : HttpMessageHandler
    {
        protected override Task<HttpResponseMessage> SendAsync(HttpRequestMessage request, CancellationToken cancellationToken)
            => Task.FromResult(new HttpResponseMessage(System.Net.HttpStatusCode.NotFound));
    }
}
