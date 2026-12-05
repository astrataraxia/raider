namespace Raider.Web.Recap;

public sealed class ChatOptions
{
    public const string SectionName = "Raider:Chat";

    public bool Enabled { get; init; } = true;

    public int? RetentionDays { get; init; }

    public string? AllowedSenderIds { get; init; }

    public HashSet<string> ParseAllowedSenderIds()
    {
        var ids = new HashSet<string>(StringComparer.Ordinal);
        if (string.IsNullOrWhiteSpace(AllowedSenderIds))
        {
            return ids;
        }

        foreach (var part in AllowedSenderIds.Split(',', StringSplitOptions.RemoveEmptyEntries | StringSplitOptions.TrimEntries))
        {
            if (!string.IsNullOrWhiteSpace(part))
            {
                ids.Add(part);
            }
        }

        return ids;
    }
}
