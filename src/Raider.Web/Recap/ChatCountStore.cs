// 즐겨찾기 CHZZK 채팅의 날짜 건수와 방송일을 SQLite에 저장한다.
using System.Collections.Concurrent;
using System.Collections.Immutable;
using Microsoft.Data.Sqlite;
using Microsoft.EntityFrameworkCore;
using Raider.Web;

namespace Raider.Web.Recap;

public sealed class ChatCountStore
{
    private readonly IDbContextFactory<ChatCountDbContext> contexts;
    private readonly ConcurrentDictionary<string, byte> trackedViewers = new(StringComparer.Ordinal);

    public ChatCountStore(IDbContextFactory<ChatCountDbContext> contexts)
    {
        this.contexts = contexts;
    }

    public ChatCountStore(string databasePath)
        : this(FactoryFor(databasePath))
    {
    }

    public Task InitializeAsync(CancellationToken cancellationToken)
        => SqliteDatabase.ExecuteAsync(contexts, async (db, token) =>
        {
            await SqliteDatabase.ConfigurePragmasAsync(db, token);
            var connection = (SqliteConnection)db.Database.GetDbConnection();

            if (await HasLegacySchemaAsync(connection, token))
            {
                throw new InvalidOperationException(
                    "Legacy chat_day_counts schema detected. Run scripts/migrate_chat_counts.py before starting Raider.");
            }

            await using var command = connection.CreateCommand();
            command.CommandText =
                """
                CREATE TABLE IF NOT EXISTS chat_channels (
                    id INTEGER PRIMARY KEY,
                    channel_id TEXT NOT NULL UNIQUE
                );
                CREATE TABLE IF NOT EXISTS chat_senders (
                    id INTEGER PRIMARY KEY,
                    sender_channel_id TEXT NOT NULL UNIQUE
                );
                CREATE TABLE IF NOT EXISTS chat_day_counts (
                    channel_id INTEGER NOT NULL,
                    sender_id INTEGER NOT NULL,
                    date_ymd INTEGER NOT NULL,
                    count INTEGER NOT NULL,
                    PRIMARY KEY (channel_id, sender_id, date_ymd)
                ) WITHOUT ROWID;
                CREATE INDEX IF NOT EXISTS idx_chat_day_counts_sender
                    ON chat_day_counts (sender_id, date_ymd);
                CREATE TABLE IF NOT EXISTS broadcast_days (
                    channel_id TEXT NOT NULL,
                    date_kst TEXT NOT NULL,
                    PRIMARY KEY (channel_id, date_kst)
                );
                CREATE TABLE IF NOT EXISTS tracked_viewers (
                    sender_channel_id TEXT NOT NULL PRIMARY KEY,
                    tracked_at_utc TEXT NOT NULL
                );
                """;
            await command.ExecuteNonQueryAsync(token);

            await LoadTrackedViewersAsync(connection, token);
        }, cancellationToken);

    public bool IsTrackedViewer(string senderChannelId)
        => !string.IsNullOrWhiteSpace(senderChannelId) && trackedViewers.ContainsKey(senderChannelId);

    public Task RegisterTrackedViewerAsync(string senderChannelId, CancellationToken cancellationToken)
    {
        RequireId(senderChannelId, nameof(senderChannelId));
        if (trackedViewers.ContainsKey(senderChannelId))
        {
            return Task.CompletedTask;
        }

        return SqliteDatabase.ExecuteAsync(contexts, async (db, token) =>
        {
            await SqliteDatabase.OpenAsync(db, token);
            var connection = (SqliteConnection)db.Database.GetDbConnection();
            await using var command = connection.CreateCommand();
            command.CommandText =
                """
                INSERT OR IGNORE INTO tracked_viewers (sender_channel_id, tracked_at_utc)
                VALUES ($senderChannelId, $trackedAtUtc);
                """;
            command.Parameters.AddWithValue("$senderChannelId", senderChannelId);
            command.Parameters.AddWithValue("$trackedAtUtc", DateTimeOffset.UtcNow.ToString("O"));
            await command.ExecuteNonQueryAsync(token);
            trackedViewers[senderChannelId] = 0;
        }, cancellationToken);
    }

    public Task<ImmutableArray<string>> ListTrackedViewersAsync(CancellationToken cancellationToken)
        => SqliteDatabase.ExecuteAsync<ChatCountDbContext, ImmutableArray<string>>(contexts, async (db, token) =>
        {
            await SqliteDatabase.OpenAsync(db, token);
            var connection = (SqliteConnection)db.Database.GetDbConnection();
            await LoadTrackedViewersAsync(connection, token);
            return trackedViewers.Keys.OrderBy(id => id, StringComparer.Ordinal).ToImmutableArray();
        }, cancellationToken);

    public Task AddChatAsync(string channelId, string senderChannelId, DateOnly date, CancellationToken cancellationToken)
        => AddChatCountsAsync([new ChatCountDelta(channelId, senderChannelId, date, 1)], cancellationToken);

    public Task AddChatCountsAsync(IReadOnlyList<ChatCountDelta> counts, CancellationToken cancellationToken)
    {
        if (counts.Count == 0)
        {
            return Task.CompletedTask;
        }

        foreach (var count in counts)
        {
            RequireId(count.ChannelId, nameof(count.ChannelId));
            RequireId(count.SenderChannelId, nameof(count.SenderChannelId));
            if (count.Count <= 0)
            {
                throw new ArgumentOutOfRangeException(nameof(counts), "A chat count must be positive.");
            }
        }

        return SqliteDatabase.ExecuteAsync(contexts, async (db, token) =>
        {
            await SqliteDatabase.OpenAsync(db, token);
            var connection = (SqliteConnection)db.Database.GetDbConnection();
            await using var transaction = (SqliteTransaction)await connection.BeginTransactionAsync(token);

            await using var insertChannel = CreateCommand(
                connection,
                transaction,
                "INSERT OR IGNORE INTO chat_channels (channel_id) VALUES ($id);");
            var insertChannelId = insertChannel.Parameters.Add("$id", SqliteType.Text);

            await using var selectChannel = CreateCommand(
                connection,
                transaction,
                "SELECT id FROM chat_channels WHERE channel_id = $id;");
            var selectChannelId = selectChannel.Parameters.Add("$id", SqliteType.Text);

            await using var insertSender = CreateCommand(
                connection,
                transaction,
                "INSERT OR IGNORE INTO chat_senders (sender_channel_id) VALUES ($id);");
            var insertSenderId = insertSender.Parameters.Add("$id", SqliteType.Text);

            await using var selectSender = CreateCommand(
                connection,
                transaction,
                "SELECT id FROM chat_senders WHERE sender_channel_id = $id;");
            var selectSenderId = selectSender.Parameters.Add("$id", SqliteType.Text);

            await using var upsertCount = CreateCommand(
                connection,
                transaction,
                """
                INSERT INTO chat_day_counts (channel_id, sender_id, date_ymd, count)
                VALUES ($channelId, $senderId, $dateYmd, $count)
                ON CONFLICT(channel_id, sender_id, date_ymd)
                DO UPDATE SET count = count + excluded.count;
                """);
            var upsertChannelParam = upsertCount.Parameters.Add("$channelId", SqliteType.Integer);
            var upsertSenderParam = upsertCount.Parameters.Add("$senderId", SqliteType.Integer);
            var upsertDateParam = upsertCount.Parameters.Add("$dateYmd", SqliteType.Integer);
            var upsertCountParam = upsertCount.Parameters.Add("$count", SqliteType.Integer);

            var channelKeys = new Dictionary<string, long>(StringComparer.Ordinal);
            var senderKeys = new Dictionary<string, long>(StringComparer.Ordinal);

            foreach (var count in counts)
            {
                if (!channelKeys.TryGetValue(count.ChannelId, out var channelKey))
                {
                    insertChannelId.Value = count.ChannelId;
                    await insertChannel.ExecuteNonQueryAsync(token);
                    selectChannelId.Value = count.ChannelId;
                    channelKey = Convert.ToInt64(await selectChannel.ExecuteScalarAsync(token));
                    channelKeys[count.ChannelId] = channelKey;
                }

                if (!senderKeys.TryGetValue(count.SenderChannelId, out var senderKey))
                {
                    insertSenderId.Value = count.SenderChannelId;
                    await insertSender.ExecuteNonQueryAsync(token);
                    selectSenderId.Value = count.SenderChannelId;
                    senderKey = Convert.ToInt64(await selectSender.ExecuteScalarAsync(token));
                    senderKeys[count.SenderChannelId] = senderKey;
                }

                upsertChannelParam.Value = channelKey;
                upsertSenderParam.Value = senderKey;
                upsertDateParam.Value = ChatCountDbContext.FormatDateInt(count.Date);
                upsertCountParam.Value = count.Count;
                await upsertCount.ExecuteNonQueryAsync(token);
            }

            await transaction.CommitAsync(token);
        }, cancellationToken);
    }

    public Task RecordBroadcastDayAsync(string channelId, DateOnly date, CancellationToken cancellationToken)
    {
        RequireId(channelId, nameof(channelId));

        return SqliteDatabase.ExecuteAsync(contexts, async (db, token) =>
        {
            await SqliteDatabase.OpenAsync(db, token);
            var connection = (SqliteConnection)db.Database.GetDbConnection();
            await using var command = connection.CreateCommand();
            command.CommandText =
                """
                INSERT OR IGNORE INTO broadcast_days (channel_id, date_kst)
                VALUES ($channelId, $dateKst);
                """;
            command.Parameters.AddWithValue("$channelId", channelId);
            command.Parameters.AddWithValue("$dateKst", ChatCountDbContext.FormatDate(date));
            await command.ExecuteNonQueryAsync(token);
        }, cancellationToken);
    }

    public Task<ImmutableArray<ChatDayCount>> ListViewerDaysAsync(string senderChannelId, CancellationToken cancellationToken)
    {
        RequireId(senderChannelId, nameof(senderChannelId));

        return SqliteDatabase.ExecuteAsync<ChatCountDbContext, ImmutableArray<ChatDayCount>>(contexts, async (db, token) =>
        {
            await SqliteDatabase.OpenAsync(db, token);
            var connection = (SqliteConnection)db.Database.GetDbConnection();
            await using var command = connection.CreateCommand();
            command.CommandText =
                """
                SELECT ch.channel_id, d.date_ymd, d.count
                FROM chat_senders s
                JOIN chat_day_counts d ON d.sender_id = s.id
                JOIN chat_channels ch ON ch.id = d.channel_id
                WHERE s.sender_channel_id = $senderChannelId
                ORDER BY d.date_ymd, ch.channel_id;
                """;
            command.Parameters.AddWithValue("$senderChannelId", senderChannelId);

            var results = ImmutableArray.CreateBuilder<ChatDayCount>();
            await using var reader = await command.ExecuteReaderAsync(token);
            while (await reader.ReadAsync(token))
            {
                results.Add(new ChatDayCount(
                    reader.GetString(0),
                    senderChannelId,
                    ChatCountDbContext.ParseDateInt(reader.GetInt32(1)),
                    reader.GetInt32(2)));
            }

            return results.ToImmutable();
        }, cancellationToken);
    }

    public Task<ImmutableArray<DateOnly>> ListBroadcastDaysAsync(string channelId, CancellationToken cancellationToken)
    {
        RequireId(channelId, nameof(channelId));

        return SqliteDatabase.ExecuteAsync<ChatCountDbContext, ImmutableArray<DateOnly>>(contexts, async (db, token) =>
        {
            await SqliteDatabase.OpenAsync(db, token);
            var connection = (SqliteConnection)db.Database.GetDbConnection();
            await using var command = connection.CreateCommand();
            command.CommandText =
                """
                SELECT date_kst
                FROM broadcast_days
                WHERE channel_id = $channelId
                ORDER BY date_kst;
                """;
            command.Parameters.AddWithValue("$channelId", channelId);

            var results = ImmutableArray.CreateBuilder<DateOnly>();
            await using var reader = await command.ExecuteReaderAsync(token);
            while (await reader.ReadAsync(token))
            {
                results.Add(ChatCountDbContext.ParseDate(reader.GetString(0)));
            }

            return results.ToImmutable();
        }, cancellationToken);
    }

    public Task<ImmutableArray<ChannelFirstSeen>> ListFirstSeenAsync(string channelId, CancellationToken cancellationToken)
    {
        RequireId(channelId, nameof(channelId));

        return SqliteDatabase.ExecuteAsync<ChatCountDbContext, ImmutableArray<ChannelFirstSeen>>(contexts, async (db, token) =>
        {
            await SqliteDatabase.OpenAsync(db, token);
            var connection = (SqliteConnection)db.Database.GetDbConnection();
            await using var command = connection.CreateCommand();
            command.CommandText =
                """
                SELECT s.sender_channel_id, fs.first_seen
                FROM (
                    SELECT d.sender_id, MIN(d.date_ymd) AS first_seen
                    FROM chat_day_counts d
                    WHERE d.channel_id = (SELECT id FROM chat_channels WHERE channel_id = $channelId)
                    GROUP BY d.sender_id
                ) fs
                JOIN chat_senders s ON s.id = fs.sender_id
                ORDER BY fs.first_seen, s.sender_channel_id;
                """;
            command.Parameters.AddWithValue("$channelId", channelId);

            var results = ImmutableArray.CreateBuilder<ChannelFirstSeen>();
            await using var reader = await command.ExecuteReaderAsync(token);
            while (await reader.ReadAsync(token))
            {
                results.Add(new ChannelFirstSeen(
                    reader.GetString(0),
                    ChatCountDbContext.ParseDateInt(reader.GetInt32(1))));
            }

            return results.ToImmutable();
        }, cancellationToken);
    }

    public Task<int> PruneOlderThanAsync(DateOnly cutoffDate, CancellationToken cancellationToken)
        => SqliteDatabase.ExecuteAsync<ChatCountDbContext, int>(contexts, async (db, token) =>
        {
            await SqliteDatabase.OpenAsync(db, token);
            var connection = (SqliteConnection)db.Database.GetDbConnection();
            var cutoffYmd = ChatCountDbContext.FormatDateInt(cutoffDate);
            var cutoffText = ChatCountDbContext.FormatDate(cutoffDate);

            var expiredDays = new List<int>();
            await using (var selectDays = connection.CreateCommand())
            {
                selectDays.CommandText =
                    """
                    SELECT DISTINCT date_ymd
                    FROM chat_day_counts
                    WHERE date_ymd < $cutoffYmd
                    ORDER BY date_ymd;
                    """;
                selectDays.Parameters.AddWithValue("$cutoffYmd", cutoffYmd);
                await using var reader = await selectDays.ExecuteReaderAsync(token);
                while (await reader.ReadAsync(token))
                {
                    expiredDays.Add(reader.GetInt32(0));
                }
            }

            var deletedRows = 0;
            foreach (var day in expiredDays)
            {
                await using var transaction = (SqliteTransaction)await connection.BeginTransactionAsync(token);
                await using var deleteDay = CreateCommand(
                    connection,
                    transaction,
                    "DELETE FROM chat_day_counts WHERE date_ymd = $dateYmd;");
                deleteDay.Parameters.AddWithValue("$dateYmd", day);
                deletedRows += await deleteDay.ExecuteNonQueryAsync(token);
                await transaction.CommitAsync(token);
            }

            int deletedBroadcastDays;
            await using (var deleteBroadcast = connection.CreateCommand())
            {
                deleteBroadcast.CommandText = "DELETE FROM broadcast_days WHERE date_kst < $cutoffText;";
                deleteBroadcast.Parameters.AddWithValue("$cutoffText", cutoffText);
                deletedBroadcastDays = await deleteBroadcast.ExecuteNonQueryAsync(token);
            }

            if (deletedRows > 0 || deletedBroadcastDays > 0)
            {
                await using var vacuum = connection.CreateCommand();
                vacuum.CommandText = "PRAGMA incremental_vacuum(500); PRAGMA wal_checkpoint(PASSIVE);";
                await vacuum.ExecuteNonQueryAsync(token);
            }

            return deletedRows;
        }, cancellationToken);

    private async Task LoadTrackedViewersAsync(SqliteConnection connection, CancellationToken cancellationToken)
    {
        await using var command = connection.CreateCommand();
        command.CommandText = "SELECT sender_channel_id FROM tracked_viewers;";
        await using var reader = await command.ExecuteReaderAsync(cancellationToken);
        while (await reader.ReadAsync(cancellationToken))
        {
            trackedViewers[reader.GetString(0)] = 0;
        }
    }

    private static async Task<bool> HasLegacySchemaAsync(SqliteConnection connection, CancellationToken cancellationToken)
    {
        await using var command = connection.CreateCommand();
        command.CommandText = "PRAGMA table_info(chat_day_counts);";
        await using var reader = await command.ExecuteReaderAsync(cancellationToken);
        while (await reader.ReadAsync(cancellationToken))
        {
            if (string.Equals(reader.GetString(1), "sender_channel_id", StringComparison.OrdinalIgnoreCase))
            {
                return true;
            }
        }

        return false;
    }

    private static SqliteCommand CreateCommand(SqliteConnection connection, SqliteTransaction transaction, string sql)
    {
        var command = connection.CreateCommand();
        command.Transaction = transaction;
        command.CommandText = sql;
        return command;
    }

    private static SqliteContextFactory<ChatCountDbContext> FactoryFor(string databasePath)
    {
        var builder = new DbContextOptionsBuilder<ChatCountDbContext>();
        builder.UseRaiderSqlite(databasePath);
        return new SqliteContextFactory<ChatCountDbContext>(() => new ChatCountDbContext(builder.Options));
    }

    private static void RequireId(string value, string name)
    {
        if (string.IsNullOrWhiteSpace(value))
        {
            throw new ArgumentException("A non-empty id is required.", name);
        }
    }
}
