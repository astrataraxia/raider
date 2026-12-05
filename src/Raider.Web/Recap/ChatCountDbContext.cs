using Microsoft.EntityFrameworkCore;

namespace Raider.Web.Recap;

public class ChatCountDbContext : DbContext
{
    public ChatCountDbContext(DbContextOptions<ChatCountDbContext> options)
        : base(options)
    {
    }

    public DbSet<BroadcastDay> BroadcastDays => Set<BroadcastDay>();

    protected override void OnModelCreating(ModelBuilder modelBuilder)
    {
        modelBuilder.Entity<BroadcastDay>(entity =>
        {
            entity.ToTable("broadcast_days");
            entity.HasKey(e => new { e.ChannelId, e.Date });

            entity.Property(e => e.ChannelId).IsRequired().HasColumnName("channel_id");
            entity.Property(e => e.Date).IsRequired().HasColumnName("date_kst");
        });
    }

    public static string FormatDate(DateOnly date)
        => date.ToString("yyyy-MM-dd", System.Globalization.CultureInfo.InvariantCulture);

    public static DateOnly ParseDate(string value)
        => DateOnly.ParseExact(value, "yyyy-MM-dd", System.Globalization.CultureInfo.InvariantCulture);

    public static int FormatDateInt(DateOnly date)
        => (date.Year * 10000) + (date.Month * 100) + date.Day;

    public static DateOnly ParseDateInt(int value)
        => new(value / 10000, (value / 100) % 100, value % 100);
}
