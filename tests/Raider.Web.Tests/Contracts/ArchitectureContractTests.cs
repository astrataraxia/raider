// 아키텍처 경계, 금지 네이밍, 금지 패키지, 플랫폼 DTO 은닉, 비동기 명명 계약을 기계적으로 강제한다.
using System.Reflection;
using System.Runtime.CompilerServices;
using System.Text.RegularExpressions;
using System.Xml.Linq;
using Microsoft.AspNetCore.Mvc;
using Raider.Web.Chzzk;
using Raider.Web.Pages;
using Raider.Web.Soop;

namespace Raider.Web.Tests.Contracts;

public sealed class ArchitectureContractTests
{
    private static readonly Assembly WebAssembly = typeof(Program).Assembly;

    [Fact]
    public void ModulesRespectNamespaceDependencyBoundaries()
    {
        var webRoot = Path.Combine(RepositoryLocator.FindRoot(), "src", "Raider.Web");
        var rules = new (string Folder, string[] ForbiddenUsings)[]
        {
            ("Live", ["Raider.Web.Chzzk", "Raider.Web.Soop", "Raider.Web.Collection", "Raider.Web.Favorites", "Raider.Web.Recap", "Raider.Web.Pages", "Microsoft.AspNetCore"]),
            ("Chzzk", ["Raider.Web.Soop", "Raider.Web.Pages", "Raider.Web.Favorites", "Raider.Web.Recap"]),
            ("Soop", ["Raider.Web.Chzzk", "Raider.Web.Pages", "Raider.Web.Favorites", "Raider.Web.Recap"]),
            ("Collection", ["Raider.Web.Chzzk", "Raider.Web.Soop", "Raider.Web.Pages", "Raider.Web.Favorites", "Raider.Web.Recap"]),
            ("Favorites", ["Raider.Web.Chzzk", "Raider.Web.Soop", "Raider.Web.Recap", "Raider.Web.Pages", "System.Net.Http"]),
            ("Recap", ["Raider.Web.Soop", "Raider.Web.Pages"]),
        };

        var violations = new List<string>();
        foreach (var (folder, forbidden) in rules)
        {
            var directory = Path.Combine(webRoot, folder);
            foreach (var file in Directory.GetFiles(directory, "*.cs", SearchOption.AllDirectories))
            {
                var content = File.ReadAllText(file);
                foreach (var disallowed in forbidden)
                {
                    if (Regex.IsMatch(content, $@"\b{Regex.Escape(disallowed)}\b"))
                    {
                        violations.Add($"{Path.GetRelativePath(webRoot, file)} references forbidden namespace '{disallowed}'.");
                    }
                }
            }
        }

        Assert.Empty(violations);
    }

    [Fact]
    public void PlatformNamespacesExposeOnlyLiveSourceClients()
    {
        var publicChzzkTypes = WebAssembly.GetExportedTypes()
            .Where(type => type.Namespace == typeof(ChzzkClient).Namespace)
            .ToArray();
        var publicSoopTypes = WebAssembly.GetExportedTypes()
            .Where(type => type.Namespace == typeof(SoopClient).Namespace)
            .ToArray();

        Assert.Equal([typeof(ChzzkClient)], publicChzzkTypes);
        Assert.Equal([typeof(SoopClient)], publicSoopTypes);
    }

    [Fact]
    public void TypesDoNotUseGenericManagerHelperUtilCommonOrBaseSuffixes()
    {
        string[] forbiddenSuffixes = ["Manager", "Helper", "Util", "Utils", "Common", "Base", "BaseService"];
        var violations = WebAssembly.GetTypes()
            .Where(type => type.Namespace is not null && type.Namespace.StartsWith("Raider.Web", StringComparison.Ordinal))
            .Where(type => !type.IsDefined(typeof(CompilerGeneratedAttribute), inherit: false))
            .Where(type => !type.Name.Contains('<'))
            .Where(type => forbiddenSuffixes.Any(suffix =>
                type.Name.EndsWith(suffix, StringComparison.Ordinal) && type.Name != suffix))
            .Select(type => type.FullName)
            .ToArray();

        Assert.Empty(violations);
    }

    [Fact]
    public void AsyncMethodsInWebAssemblyEndWithAsyncSuffix()
    {
        var violations = new List<string>();
        foreach (var type in WebAssembly.GetTypes())
        {
            if (type.Namespace is null || !type.Namespace.StartsWith("Raider.Web", StringComparison.Ordinal))
            {
                continue;
            }

            if (type.IsDefined(typeof(CompilerGeneratedAttribute), inherit: false))
            {
                continue;
            }

            foreach (var method in type.GetMethods(BindingFlags.Public | BindingFlags.NonPublic | BindingFlags.Instance | BindingFlags.Static | BindingFlags.DeclaredOnly))
            {
                if (method.IsSpecialName || method.IsDefined(typeof(CompilerGeneratedAttribute), inherit: false))
                {
                    continue;
                }

                if (!method.IsDefined(typeof(AsyncStateMachineAttribute), inherit: false))
                {
                    continue;
                }

                if (!method.Name.EndsWith("Async", StringComparison.Ordinal))
                {
                    violations.Add($"{type.FullName}.{method.Name}");
                }
            }
        }

        Assert.Empty(violations);
    }

    [Fact]
    public void WebProjectDoesNotAddDisallowedInfrastructurePackages()
    {
        var csprojPath = Path.Combine(RepositoryLocator.FindRoot(), "src", "Raider.Web", "Raider.Web.csproj");
        var document = XDocument.Load(csprojPath);
        var packages = document.Descendants("PackageReference")
            .Select(element => element.Attribute("Include")?.Value)
            .Where(name => !string.IsNullOrWhiteSpace(name))
            .Cast<string>()
            .ToArray();

        string[] disallowedPrefixes =
        [
            "StackExchange.Redis",
            "Npgsql",
            "MediatR",
            "Microsoft.AspNetCore.SignalR",
            "Elastic",
            "OpenSearch",
            "DotNetEnv",
            "Serilog",
            "NLog",
            "Autofac",
        ];

        var violations = packages
            .Where(package => disallowedPrefixes.Any(prefix =>
                package.StartsWith(prefix, StringComparison.OrdinalIgnoreCase)))
            .ToArray();

        Assert.Empty(violations);
    }

    [Fact]
    public void HomeFilterQueryParametersArePreservedInSiteHeaderRefreshForm()
    {
        var headerPath = Path.Combine(RepositoryLocator.FindRoot(), "src", "Raider.Web", "Pages", "Shared", "_SiteHeader.cshtml");
        var headerMarkup = File.ReadAllText(headerPath);

        var queryNames = typeof(IndexModel)
            .GetProperties(BindingFlags.Public | BindingFlags.Instance)
            .Select(property => (Property: property, Attr: property.GetCustomAttribute<BindPropertyAttribute>()))
            .Where(item => item.Attr is { SupportsGet: true })
            .Select(item => (item.Attr!.Name ?? item.Property.Name).ToLowerInvariant())
            .Where(name => name != "p")
            .ToArray();

        var missing = queryNames
            .Where(name => !Regex.IsMatch(headerMarkup, $@"<input\s+type=""hidden""\s+name=""{Regex.Escape(name)}""", RegexOptions.IgnoreCase))
            .ToArray();

        Assert.Empty(missing);
    }
}
