// 아키텍처 경계, 금지 네이밍, 금지 패키지, 플랫폼 DTO 은닉, 비동기 명명, 쿼리 파라미터 보존 계약을 기계적으로 강제한다.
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
        var rules = new (string Folder, string NamespacePrefix, string[] ForbiddenNamespaces)[]
        {
            ("Live", "Raider.Web.Live", ["Raider.Web.Chzzk", "Raider.Web.Soop", "Raider.Web.Collection", "Raider.Web.Favorites", "Raider.Web.Recap", "Raider.Web.Pages", "Microsoft.AspNetCore"]),
            ("Chzzk", "Raider.Web.Chzzk", ["Raider.Web.Soop", "Raider.Web.Pages", "Raider.Web.Favorites", "Raider.Web.Recap"]),
            ("Soop", "Raider.Web.Soop", ["Raider.Web.Chzzk", "Raider.Web.Pages", "Raider.Web.Favorites", "Raider.Web.Recap"]),
            ("Collection", "Raider.Web.Collection", ["Raider.Web.Chzzk", "Raider.Web.Soop", "Raider.Web.Pages", "Raider.Web.Favorites", "Raider.Web.Recap"]),
            ("Favorites", "Raider.Web.Favorites", ["Raider.Web.Chzzk", "Raider.Web.Soop", "Raider.Web.Recap", "Raider.Web.Pages", "System.Net.Http"]),
            ("Recap", "Raider.Web.Recap", ["Raider.Web.Soop", "Raider.Web.Pages"]),
        };

        var violations = new List<string>();
        var scannedFileCount = 0;

        foreach (var (folder, namespacePrefix, forbidden) in rules)
        {
            var directory = Path.Combine(webRoot, folder);
            var files = Directory.GetFiles(directory, "*.cs", SearchOption.AllDirectories);
            Assert.NotEmpty(files);
            scannedFileCount += files.Length;

            var shortForbidden = forbidden
                .Where(ns => ns.StartsWith("Raider.Web.", StringComparison.Ordinal))
                .Select(ns => ns["Raider.Web.".Length..])
                .ToArray();

            foreach (var file in files)
            {
                var content = File.ReadAllText(file);
                foreach (var disallowed in forbidden)
                {
                    if (Regex.IsMatch(content, $@"\b{Regex.Escape(disallowed)}\b"))
                    {
                        violations.Add($"{Path.GetRelativePath(webRoot, file)} references forbidden namespace '{disallowed}'.");
                    }
                }

                foreach (var shortNs in shortForbidden)
                {
                    if (Regex.IsMatch(content, $@"(?<!\.)\b{Regex.Escape(shortNs)}\.[A-Z][A-Za-z0-9_]*"))
                    {
                        violations.Add($"{Path.GetRelativePath(webRoot, file)} references forbidden short namespace '{shortNs}.*'.");
                    }
                }
            }

            // Also inspect compiled reflection signatures in the module namespace.
            var moduleTypes = WebAssembly.GetTypes()
                .Where(type => type.Namespace == namespacePrefix && !type.IsDefined(typeof(CompilerGeneratedAttribute), inherit: false))
                .ToArray();
            Assert.NotEmpty(moduleTypes);

            foreach (var type in moduleTypes)
            {
                foreach (var referencedType in CollectReferencedTypes(type))
                {
                    var refNs = referencedType.Namespace;
                    if (refNs is not null && forbidden.Any(f => refNs == f || refNs.StartsWith(f + ".", StringComparison.Ordinal)))
                    {
                        violations.Add($"{type.FullName} references forbidden type '{referencedType.FullName}'.");
                    }
                }
            }
        }

        Assert.True(scannedFileCount > 0);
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
        var inspectedTypes = WebAssembly.GetTypes()
            .Where(type => type.Namespace is not null && type.Namespace.StartsWith("Raider.Web", StringComparison.Ordinal))
            .Where(type => !type.IsDefined(typeof(CompilerGeneratedAttribute), inherit: false))
            .Where(type => !type.Name.Contains('<'))
            .ToArray();

        Assert.NotEmpty(inspectedTypes);

        var violations = inspectedTypes
            .Where(type => forbiddenSuffixes.Any(suffix => type.Name.EndsWith(suffix, StringComparison.Ordinal)))
            .Select(type => type.FullName)
            .ToArray();

        Assert.Empty(violations);
    }

    [Fact]
    public void AsyncMethodsInWebAssemblyEndWithAsyncSuffix()
    {
        var inspectedAsyncCount = 0;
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

                var isAsync = method.IsDefined(typeof(AsyncStateMachineAttribute), inherit: false)
                    || IsTaskLikeReturnType(method.ReturnType);
                if (!isAsync)
                {
                    continue;
                }

                inspectedAsyncCount++;
                if (!method.Name.EndsWith("Async", StringComparison.Ordinal))
                {
                    violations.Add($"{type.FullName}.{method.Name}");
                }
            }
        }

        Assert.True(inspectedAsyncCount > 0, "Expected at least one async method to be inspected.");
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

        Assert.NotEmpty(packages);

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
        var refreshFormMatch = Regex.Match(
            headerMarkup,
            @"<form\b[^>]*data-refresh-form[^>]*>(?<inner>.*?)</form>",
            RegexOptions.Singleline | RegexOptions.IgnoreCase);

        Assert.True(refreshFormMatch.Success, "Could not locate data-refresh-form in _SiteHeader.cshtml.");
        var refreshFormBody = refreshFormMatch.Groups["inner"].Value;

        var queryNames = typeof(IndexModel)
            .GetProperties(BindingFlags.Public | BindingFlags.Instance)
            .Select(property => (Property: property, Attr: property.GetCustomAttribute<BindPropertyAttribute>()))
            .Where(item => item.Attr is { SupportsGet: true })
            .Select(item => (item.Attr!.Name ?? item.Property.Name).ToLowerInvariant())
            .Where(name => name != "p")
            .ToArray();

        Assert.NotEmpty(queryNames);

        var missing = queryNames
            .Where(name => !Regex.IsMatch(refreshFormBody, $@"<input\s+type=""hidden""\s+name=""{Regex.Escape(name)}""", RegexOptions.IgnoreCase))
            .ToArray();

        Assert.Empty(missing);
    }

    private static bool IsTaskLikeReturnType(Type returnType)
    {
        if (returnType == typeof(Task) || returnType == typeof(ValueTask))
        {
            return true;
        }

        if (returnType.IsGenericType)
        {
            var genericDef = returnType.GetGenericTypeDefinition();
            return genericDef == typeof(Task<>) || genericDef == typeof(ValueTask<>);
        }

        return false;
    }

    private static IEnumerable<Type> CollectReferencedTypes(Type type)
    {
        const BindingFlags Flags = BindingFlags.Public | BindingFlags.NonPublic | BindingFlags.Instance | BindingFlags.Static | BindingFlags.DeclaredOnly;
        foreach (var field in type.GetFields(Flags))
        {
            yield return field.FieldType;
        }

        foreach (var prop in type.GetProperties(Flags))
        {
            yield return prop.PropertyType;
        }

        foreach (var ctor in type.GetConstructors(Flags))
        {
            foreach (var p in ctor.GetParameters())
            {
                yield return p.ParameterType;
            }
        }

        foreach (var method in type.GetMethods(Flags))
        {
            yield return method.ReturnType;
            foreach (var p in method.GetParameters())
            {
                yield return p.ParameterType;
            }
        }
    }
}
