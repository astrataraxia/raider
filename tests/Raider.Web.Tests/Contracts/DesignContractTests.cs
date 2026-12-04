// 디자인 시스템의 기계적 계약(단일 CSS, 다크 토큰, 외부 폰트 CDN 금지, Html.Raw 제한, 헤더 메뉴)을 강제한다.
using System.Text.RegularExpressions;

namespace Raider.Web.Tests.Contracts;

public sealed class DesignContractTests
{
    [Fact]
    public void StylesheetIsSingleFileWithRequiredDarkTokensAndAccessibilityRules()
    {
        var cssDirectory = Path.Combine(RepositoryLocator.FindRoot(), "src", "Raider.Web", "wwwroot", "css");
        var cssFiles = Directory.GetFiles(cssDirectory, "*.css", SearchOption.AllDirectories);

        var siteCssPath = Assert.Single(cssFiles);
        Assert.Equal("site.css", Path.GetFileName(siteCssPath));

        var css = File.ReadAllText(siteCssPath);
        Assert.Contains("color-scheme: dark;", css, StringComparison.Ordinal);
        Assert.Contains("--color-bg:", css, StringComparison.Ordinal);
        Assert.Contains("--color-brand:", css, StringComparison.Ordinal);
        Assert.Contains("--color-chzzk:", css, StringComparison.Ordinal);
        Assert.Contains("--color-soop:", css, StringComparison.Ordinal);
        Assert.Contains("tabular-nums", css, StringComparison.Ordinal);
        Assert.Contains(":focus-visible", css, StringComparison.Ordinal);
        Assert.Contains("prefers-reduced-motion", css, StringComparison.Ordinal);
        Assert.DoesNotContain("fonts.googleapis.com", css, StringComparison.OrdinalIgnoreCase);
        Assert.DoesNotContain("fonts.gstatic.com", css, StringComparison.OrdinalIgnoreCase);
        Assert.DoesNotContain("cdn.jsdelivr.net", css, StringComparison.OrdinalIgnoreCase);
        Assert.DoesNotMatch(@"@import\s+url\s*\(\s*[""']?https?://", css);
    }

    [Fact]
    public void RazorPagesDoNotLoadExternalFontCdnsOrUseUnrestrictedHtmlRaw()
    {
        var pagesDirectory = Path.Combine(RepositoryLocator.FindRoot(), "src", "Raider.Web", "Pages");
        var razorFiles = Directory.GetFiles(pagesDirectory, "*.cshtml", SearchOption.AllDirectories);
        Assert.NotEmpty(razorFiles);

        foreach (var file in razorFiles)
        {
            var content = File.ReadAllText(file);
            Assert.DoesNotContain("fonts.googleapis.com", content, StringComparison.OrdinalIgnoreCase);
            Assert.DoesNotContain("fonts.gstatic.com", content, StringComparison.OrdinalIgnoreCase);

            var rawMatches = Regex.Matches(content, @"Html\.Raw\s*\(");
            foreach (Match match in rawMatches)
            {
                var windowLength = Math.Min(120, content.Length - match.Index);
                var snippet = content.Substring(match.Index, windowLength);
                Assert.Contains("type=\"importmap\"", snippet, StringComparison.Ordinal);
            }
        }
    }

    [Fact]
    public void SiteHeaderContainsOnlyLiveRecapAndStatusNavigationItems()
    {
        var sharedDirectory = Path.Combine(RepositoryLocator.FindRoot(), "src", "Raider.Web", "Pages", "Shared");
        var headerFiles = Directory.GetFiles(sharedDirectory, "*Header*.cshtml", SearchOption.AllDirectories);
        var headerPath = Assert.Single(headerFiles);
        var content = File.ReadAllText(headerPath);

        var navMatch = Regex.Match(content, @"<nav\b[^>]*class=""main-nav""[^>]*>(?<inner>.*?)</nav>", RegexOptions.Singleline);
        Assert.True(navMatch.Success, "Could not locate main-nav element in _SiteHeader.cshtml.");

        var labels = Regex.Matches(navMatch.Groups["inner"].Value, @"<a\b[^>]*>(?<label>[^<]+)</a>")
            .Select(match => match.Groups["label"].Value.Trim())
            .ToArray();

        Assert.Equal(["라이브", "리캡", "상태"], labels);
    }
}
