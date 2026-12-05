// CHZZK 채팅 날짜 건수와 방송일 저장 계약을 검증한다.
using Microsoft.Data.Sqlite;
using Raider.Web.Recap;

namespace Raider.Web.Tests.Recap;

public sealed class ChatCountStoreTests : IDisposable
{
    private readonly string directory = Path.Combine(Path.GetTempPath(), $"raider-chat-{Guid.NewGuid():N}");

    [Fact]
    public async Task SameSenderAndDayAddsToCountAndSurvivesReopen()
    {
        Directory.CreateDirectory(directory);
        var path = Path.Combine(directory, "raider.db");
        var store = new ChatCountStore(path);
        await store.InitializeAsync(CancellationToken.None);
        var day = new DateOnly(2026, 9, 18);

        await store.AddChatAsync("home", "me", day, CancellationToken.None);
        await store.AddChatAsync("home", "me", day, CancellationToken.None);

        var reopened = new ChatCountStore(path);
        await reopened.InitializeAsync(CancellationToken.None);
        var counts = await reopened.ListViewerDaysAsync("me", CancellationToken.None);

        var row = Assert.Single(counts);
        Assert.Equal("home", row.ChannelId);
        Assert.Equal("me", row.SenderChannelId);
        Assert.Equal(day, row.Date);
        Assert.Equal(2, row.Count);
    }

    [Fact]
    public async Task BatchAddsCountsForSeveralSendersAndSurvivesReopen()
    {
        Directory.CreateDirectory(directory);
        var path = Path.Combine(directory, "raider.db");
        var store = new ChatCountStore(path);
        await store.InitializeAsync(CancellationToken.None);
        var day = new DateOnly(2026, 9, 18);

        await store.AddChatAsync("home", "me", day, CancellationToken.None);
        await store.AddChatCountsAsync(
            [
                new ChatCountDelta("home", "me", day, 3),
                new ChatCountDelta("home", "other", day, 2),
            ],
            CancellationToken.None);

        var reopened = new ChatCountStore(path);
        await reopened.InitializeAsync(CancellationToken.None);
        var counts = await reopened.ListViewerDaysAsync("me", CancellationToken.None);
        var other = await reopened.ListViewerDaysAsync("other", CancellationToken.None);

        Assert.Equal(4, Assert.Single(counts).Count);
        Assert.Equal(2, Assert.Single(other).Count);
    }

    [Fact]
    public async Task EmptyBatchWritesNothing()
    {
        Directory.CreateDirectory(directory);
        var store = new ChatCountStore(Path.Combine(directory, "raider.db"));
        await store.InitializeAsync(CancellationToken.None);

        await store.AddChatCountsAsync([], CancellationToken.None);

        Assert.Empty(await store.ListViewerDaysAsync("me", CancellationToken.None));
    }

    [Fact]
    public async Task NonPositiveBatchCountIsRejected()
    {
        var store = new ChatCountStore(Path.Combine(directory, "raider.db"));
        var day = new DateOnly(2026, 9, 18);

        await Assert.ThrowsAsync<ArgumentOutOfRangeException>(() =>
            store.AddChatCountsAsync([new ChatCountDelta("home", "me", day, 0)], CancellationToken.None));
    }

    [Fact]
    public async Task DifferentDaysAndSendersStaySeparate()
    {
        Directory.CreateDirectory(directory);
        var store = new ChatCountStore(Path.Combine(directory, "raider.db"));
        await store.InitializeAsync(CancellationToken.None);
        var monday = new DateOnly(2026, 9, 14);
        var tuesday = new DateOnly(2026, 9, 15);

        await store.AddChatAsync("home", "me", monday, CancellationToken.None);
        await store.AddChatAsync("home", "other", monday, CancellationToken.None);
        await store.AddChatAsync("home", "me", tuesday, CancellationToken.None);

        var mine = await store.ListViewerDaysAsync("me", CancellationToken.None);

        Assert.Equal(2, mine.Length);
        Assert.Equal(1, mine.Single(row => row.Date == monday).Count);
        Assert.Equal(1, mine.Single(row => row.Date == tuesday).Count);
    }

    [Fact]
    public async Task BroadcastDayIsRecordedOnceAndListed()
    {
        Directory.CreateDirectory(directory);
        var store = new ChatCountStore(Path.Combine(directory, "raider.db"));
        await store.InitializeAsync(CancellationToken.None);
        var day = new DateOnly(2026, 9, 18);

        await store.RecordBroadcastDayAsync("home", day, CancellationToken.None);
        await store.RecordBroadcastDayAsync("home", day, CancellationToken.None);

        var days = await store.ListBroadcastDaysAsync("home", CancellationToken.None);

        Assert.Equal(day, Assert.Single(days));
    }

    [Fact]
    public async Task FirstSeenDatesAreEarliestChatDayPerSender()
    {
        Directory.CreateDirectory(directory);
        var store = new ChatCountStore(Path.Combine(directory, "raider.db"));
        await store.InitializeAsync(CancellationToken.None);

        await store.AddChatAsync("home", "early", new DateOnly(2026, 6, 1), CancellationToken.None);
        await store.AddChatAsync("home", "me", new DateOnly(2026, 6, 2), CancellationToken.None);
        await store.AddChatAsync("home", "early", new DateOnly(2026, 6, 10), CancellationToken.None);

        var firstSeen = await store.ListFirstSeenAsync("home", CancellationToken.None);

        Assert.Equal(new DateOnly(2026, 6, 1), firstSeen.Single(row => row.SenderChannelId == "early").FirstSeen);
        Assert.Equal(new DateOnly(2026, 6, 2), firstSeen.Single(row => row.SenderChannelId == "me").FirstSeen);
    }

    [Fact]
    public async Task ExistingFavoritesDatabaseGainsChatTables()
    {
        Directory.CreateDirectory(directory);
        var path = Path.Combine(directory, "raider.db");
        var favorites = new Raider.Web.Favorites.FavoriteStore(path);
        await favorites.InitializeAsync(CancellationToken.None);

        var store = new ChatCountStore(path);
        await store.InitializeAsync(CancellationToken.None);
        await store.AddChatAsync("home", "me", new DateOnly(2026, 9, 18), CancellationToken.None);

        Assert.Single(await store.ListViewerDaysAsync("me", CancellationToken.None));
    }

    [Fact]
    public async Task SchemaUsesWithoutRowIdSenderIndexWalAndIncrementalAutoVacuum()
    {
        Directory.CreateDirectory(directory);
        var path = Path.Combine(directory, "raider.db");
        var store = new ChatCountStore(path);
        await store.InitializeAsync(CancellationToken.None);

        await using var connection = new SqliteConnection($"Data Source={path};Pooling=false");
        await connection.OpenAsync(CancellationToken.None);

        await using var sqlCommand = connection.CreateCommand();
        sqlCommand.CommandText = "SELECT sql FROM sqlite_master WHERE type = 'table' AND name = 'chat_day_counts';";
        var tableSql = (string?)await sqlCommand.ExecuteScalarAsync(CancellationToken.None);
        Assert.NotNull(tableSql);
        Assert.Contains("WITHOUT ROWID", tableSql, StringComparison.OrdinalIgnoreCase);

        await using var indexCommand = connection.CreateCommand();
        indexCommand.CommandText = "SELECT name FROM sqlite_master WHERE type = 'index' AND name = 'idx_chat_day_counts_sender';";
        Assert.Equal("idx_chat_day_counts_sender", (string?)await indexCommand.ExecuteScalarAsync(CancellationToken.None));

        await using var journalCommand = connection.CreateCommand();
        journalCommand.CommandText = "PRAGMA journal_mode;";
        Assert.Equal("wal", ((string?)await journalCommand.ExecuteScalarAsync(CancellationToken.None))?.ToLowerInvariant());

        await using var vacuumCommand = connection.CreateCommand();
        vacuumCommand.CommandText = "PRAGMA auto_vacuum;";
        Assert.Equal(2L, Convert.ToInt64(await vacuumCommand.ExecuteScalarAsync(CancellationToken.None)));
    }

    [Fact]
    public async Task BatchWithDuplicateKeysAccumulatesCounts()
    {
        Directory.CreateDirectory(directory);
        var path = Path.Combine(directory, "raider.db");
        var store = new ChatCountStore(path);
        await store.InitializeAsync(CancellationToken.None);
        var day = new DateOnly(2026, 9, 18);

        await store.AddChatCountsAsync(
            [
                new ChatCountDelta("home", "me", day, 2),
                new ChatCountDelta("home", "me", day, 5),
                new ChatCountDelta("away", "me", day, 3),
            ],
            CancellationToken.None);

        var rows = await store.ListViewerDaysAsync("me", CancellationToken.None);

        Assert.Equal(2, rows.Length);
        Assert.Equal(3, rows.Single(row => row.ChannelId == "away").Count);
        Assert.Equal(7, rows.Single(row => row.ChannelId == "home").Count);
    }

    [Fact]
    public async Task InitializeRejectsLegacyTextSchema()
    {
        Directory.CreateDirectory(directory);
        var path = Path.Combine(directory, "raider.db");
        await using (var connection = new SqliteConnection($"Data Source={path};Pooling=false"))
        {
            await connection.OpenAsync(CancellationToken.None);
            await using var command = connection.CreateCommand();
            command.CommandText =
                """
                CREATE TABLE chat_day_counts (
                    channel_id TEXT NOT NULL,
                    sender_channel_id TEXT NOT NULL,
                    date_kst TEXT NOT NULL,
                    count INTEGER NOT NULL,
                    PRIMARY KEY (channel_id, sender_channel_id, date_kst)
                );
                """;
            await command.ExecuteNonQueryAsync(CancellationToken.None);
        }

        var store = new ChatCountStore(path);
        var exception = await Assert.ThrowsAsync<InvalidOperationException>(() =>
            store.InitializeAsync(CancellationToken.None));
        Assert.Contains("migrate_chat_counts.py", exception.Message, StringComparison.Ordinal);
    }

    [Fact]
    public async Task PruneOlderThanRemovesExpiredRowsAndPreservesBoundary()
    {
        Directory.CreateDirectory(directory);
        var path = Path.Combine(directory, "raider.db");
        var store = new ChatCountStore(path);
        await store.InitializeAsync(CancellationToken.None);

        var expired = new DateOnly(2026, 6, 1);
        var boundary = new DateOnly(2026, 6, 10);
        var recent = new DateOnly(2026, 6, 15);

        await store.AddChatAsync("home", "me", expired, CancellationToken.None);
        await store.AddChatAsync("home", "me", boundary, CancellationToken.None);
        await store.AddChatAsync("home", "me", recent, CancellationToken.None);
        await store.RecordBroadcastDayAsync("home", expired, CancellationToken.None);
        await store.RecordBroadcastDayAsync("home", boundary, CancellationToken.None);

        var deleted = await store.PruneOlderThanAsync(boundary, CancellationToken.None);

        Assert.Equal(1, deleted);
        Assert.Equal([boundary, recent], (await store.ListViewerDaysAsync("me", CancellationToken.None)).Select(r => r.Date).ToArray());
        Assert.Equal([boundary], (await store.ListBroadcastDaysAsync("home", CancellationToken.None)).ToArray());
    }

    [Fact]
    public async Task ConcurrentWritesAndReadsSucceedInWalMode()
    {
        Directory.CreateDirectory(directory);
        var path = Path.Combine(directory, "raider.db");
        var store = new ChatCountStore(path);
        await store.InitializeAsync(CancellationToken.None);
        var day = new DateOnly(2026, 9, 18);

        var writers = Enumerable.Range(0, 8)
            .Select(index => store.AddChatCountsAsync(
                [new ChatCountDelta("home", $"viewer-{index % 2}", day, 1)],
                CancellationToken.None));
        var readers = Enumerable.Range(0, 8)
            .Select(_ => store.ListFirstSeenAsync("home", CancellationToken.None));

        await Task.WhenAll(writers);
        await Task.WhenAll(readers);

        var viewer0 = await store.ListViewerDaysAsync("viewer-0", CancellationToken.None);
        var viewer1 = await store.ListViewerDaysAsync("viewer-1", CancellationToken.None);
        Assert.Equal(4, Assert.Single(viewer0).Count);
        Assert.Equal(4, Assert.Single(viewer1).Count);
    }

    [Fact]
    public async Task TrackedViewersPersistAcrossStoreReopen()
    {
        Directory.CreateDirectory(directory);
        var path = Path.Combine(directory, "raider.db");
        var store = new ChatCountStore(path);
        await store.InitializeAsync(CancellationToken.None);

        Assert.False(store.IsTrackedViewer("me"));
        await store.RegisterTrackedViewerAsync("me", CancellationToken.None);
        await store.RegisterTrackedViewerAsync("me", CancellationToken.None);
        Assert.True(store.IsTrackedViewer("me"));

        var reopened = new ChatCountStore(path);
        await reopened.InitializeAsync(CancellationToken.None);

        Assert.True(reopened.IsTrackedViewer("me"));
        Assert.Equal(["me"], (await reopened.ListTrackedViewersAsync(CancellationToken.None)).ToArray());
    }

    public void Dispose()
    {
        if (Directory.Exists(directory))
        {
            Directory.Delete(directory, true);
        }
    }
}
