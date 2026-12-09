// 채팅 집계 날짜는 서버 타임존과 무관하게 Asia/Seoul 역일이다.
namespace Raider.Web.Recap;

public static class SeoulCalendar
{
    public static TimeZoneInfo Zone { get; } = Resolve();

    public static DateOnly DateFrom(DateTimeOffset instant)
        => DateOnly.FromDateTime(TimeZoneInfo.ConvertTime(instant, Zone).DateTime);

    private static TimeZoneInfo Resolve()
    {
        foreach (var id in new[] { "Asia/Seoul", "Korea Standard Time" })
        {
            try
            {
                return TimeZoneInfo.FindSystemTimeZoneById(id);
            }
            catch (TimeZoneNotFoundException)
            {
            }
            catch (InvalidTimeZoneException)
            {
            }
        }

        return TimeZoneInfo.CreateCustomTimeZone(
            "Asia/Seoul",
            TimeSpan.FromHours(9),
            "Korea Standard Time",
            "Korea Standard Time");
    }
}
