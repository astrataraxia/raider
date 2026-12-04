// 컨테이너 보안 제한, 옵션 비밀값 비노출, 익명 fixture 계약을 기계적으로 강제한다.
using System.Text.RegularExpressions;
using Raider.Web.Configuration;

namespace Raider.Web.Tests.Contracts;

public sealed class SecurityAndDeploymentContractTests
{
    [Fact]
    public void DockerfileRunsAsNonRootAppUserAndChecksLiveHealth()
    {
        var dockerfile = File.ReadAllText(Path.Combine(RepositoryLocator.FindRoot(), "Dockerfile"));

        Assert.Contains("USER app", dockerfile, StringComparison.Ordinal);
        Assert.Contains("/health/live", dockerfile, StringComparison.Ordinal);
    }

    [Fact]
    public void DockerComposeEnforcesReadOnlyRootAndResourceLimits()
    {
        var compose = File.ReadAllText(Path.Combine(RepositoryLocator.FindRoot(), "docker-compose.yml"));

        Assert.Contains("read_only: true", compose, StringComparison.Ordinal);
        Assert.Contains("no-new-privileges:true", compose, StringComparison.Ordinal);
        Assert.Contains("mem_limit: 256m", compose, StringComparison.Ordinal);
        Assert.Contains("cpus: 1.0", compose, StringComparison.Ordinal);
        Assert.Contains("pids_limit: 128", compose, StringComparison.Ordinal);
    }

    [Fact]
    public void PlatformOptionsToStringDoesNotExposeCredentials()
    {
        var chzzk = new ChzzkOptions
        {
            ClientId = "secret-chzzk-id",
            ClientSecret = "secret-chzzk-key",
            RedirectUri = "https://example.invalid/callback",
        };
        var soop = new SoopOptions
        {
            ClientId = "secret-soop-id",
        };

        var chzzkText = chzzk.ToString() ?? string.Empty;
        var soopText = soop.ToString() ?? string.Empty;

        Assert.DoesNotContain("secret-chzzk-id", chzzkText, StringComparison.Ordinal);
        Assert.DoesNotContain("secret-chzzk-key", chzzkText, StringComparison.Ordinal);
        Assert.DoesNotContain("secret-soop-id", soopText, StringComparison.Ordinal);
    }

    [Fact]
    public void FixturesDoNotContainRealTokensCookiesOrSecrets()
    {
        var fixturesDirectory = Path.Combine(RepositoryLocator.FindRoot(), "fixtures");
        var fixtureFiles = Directory.GetFiles(fixturesDirectory, "*.json", SearchOption.AllDirectories);
        Assert.NotEmpty(fixtureFiles);

        foreach (var file in fixtureFiles)
        {
            var content = File.ReadAllText(file);
            Assert.DoesNotMatch(new Regex(@"(NID_AUT|NID_SES|Bearer\s+[A-Za-z0-9._-]{20,}|clientSecret""\s*:\s*""[^""]{8,})", RegexOptions.IgnoreCase), content);
        }
    }
}
