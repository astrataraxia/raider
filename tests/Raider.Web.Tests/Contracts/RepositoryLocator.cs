namespace Raider.Web.Tests.Contracts;

internal static class RepositoryLocator
{
    public static string FindRoot()
    {
        var directory = new DirectoryInfo(AppContext.BaseDirectory);

        while (directory is not null)
        {
            if (File.Exists(Path.Combine(directory.FullName, "Raider.slnx")))
            {
                return directory.FullName;
            }

            directory = directory.Parent;
        }

        throw new DirectoryNotFoundException("Raider.slnx를 포함한 저장소 루트를 찾지 못했습니다.");
    }
}
