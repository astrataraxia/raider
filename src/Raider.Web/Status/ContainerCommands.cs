// 쉘이 없는 경량(chiseled) 컨테이너에서 사용하는 헬스체크 프로브 및 데이터 디렉터리 초기화 명령을 제공한다.
using System.Globalization;
using System.Net;
using System.Runtime.InteropServices;
using System.Text.Json;

namespace Raider.Web.Status;

public static class ContainerCommands
{
    public const string HealthCheckFlag = "--healthcheck";
    public const string InitDataFlag = "--init-data";

    private const uint DefaultAppUid = 1654;

    public static async Task<int?> TryRunAsync(string[] args)
    {
        if (args.Length == 0)
        {
            return null;
        }

        if (string.Equals(args[0], HealthCheckFlag, StringComparison.Ordinal))
        {
            var url = args.Length > 1 && !string.IsNullOrWhiteSpace(args[1])
                ? args[1]
                : BuildDefaultHealthCheckUrl();
            return await RunHealthCheckAsync(url);
        }

        if (string.Equals(args[0], InitDataFlag, StringComparison.Ordinal))
        {
            var dataDirectory = args.Length > 1 && !string.IsNullOrWhiteSpace(args[1])
                ? args[1]
                : "/data";
            return RunInitData(dataDirectory);
        }

        return null;
    }

    public static async Task<int> RunHealthCheckAsync(string url, HttpMessageHandler? handler = null)
    {
        if (!Uri.TryCreate(url, UriKind.Absolute, out var uri)
            || (uri.Scheme != Uri.UriSchemeHttp && uri.Scheme != Uri.UriSchemeHttps))
        {
            return 1;
        }

        var disposeHandler = handler is null;
        var effectiveHandler = handler ?? new SocketsHttpHandler
        {
            AllowAutoRedirect = false,
            ConnectTimeout = TimeSpan.FromSeconds(2),
        };

        try
        {
            using var client = new HttpClient(effectiveHandler, disposeHandler)
            {
                Timeout = TimeSpan.FromSeconds(3),
            };
            using var response = await client.GetAsync(uri);
            if (response.StatusCode != HttpStatusCode.OK)
            {
                return 1;
            }

            await using var stream = await response.Content.ReadAsStreamAsync();
            using var document = await JsonDocument.ParseAsync(stream);
            if (!document.RootElement.TryGetProperty("status", out var statusProperty))
            {
                return 1;
            }

            var status = statusProperty.GetString();
            return string.Equals(status, "Healthy", StringComparison.OrdinalIgnoreCase)
                || string.Equals(status, "Degraded", StringComparison.OrdinalIgnoreCase)
                ? 0
                : 1;
        }
        catch (Exception)
        {
            return 1;
        }
    }

    public static int RunInitData(string dataDirectory)
    {
        try
        {
            var dpKeysDirectory = Path.Combine(dataDirectory, "dp-keys");
            Directory.CreateDirectory(dpKeysDirectory);

            if (OperatingSystem.IsLinux())
            {
                var appUid = ResolveAppUid();
                ChownPath(dataDirectory, appUid, appUid);
                ChownPath(dpKeysDirectory, appUid, appUid);

                var dbPath = Path.Combine(dataDirectory, "raider.db");
                if (File.Exists(dbPath))
                {
                    ChownPath(dbPath, appUid, appUid);
                }
            }

            return 0;
        }
        catch (Exception)
        {
            return 1;
        }
    }

    private static string BuildDefaultHealthCheckUrl()
    {
        var ports = Environment.GetEnvironmentVariable("ASPNETCORE_HTTP_PORTS");
        var port = 8080;
        if (!string.IsNullOrWhiteSpace(ports))
        {
            var firstPort = ports.Split(';', StringSplitOptions.RemoveEmptyEntries | StringSplitOptions.TrimEntries)[0];
            if (int.TryParse(firstPort, NumberStyles.None, CultureInfo.InvariantCulture, out var parsed)
                && parsed is > 0 and <= 65535)
            {
                port = parsed;
            }
        }

        return $"http://127.0.0.1:{port.ToString(CultureInfo.InvariantCulture)}/health/live";
    }

    private static uint ResolveAppUid()
    {
        var raw = Environment.GetEnvironmentVariable("APP_UID");
        return uint.TryParse(raw, NumberStyles.None, CultureInfo.InvariantCulture, out var uid)
            ? uid
            : DefaultAppUid;
    }

    private static void ChownPath(string path, uint uid, uint gid)
    {
        if (NativeMethods.Chown(path, uid, gid) != 0)
        {
            var error = Marshal.GetLastPInvokeError();
            throw new IOException($"chown failed for '{path}' with errno {error}.");
        }
    }

    private static class NativeMethods
    {
        [DllImport("libc", EntryPoint = "chown", SetLastError = true, CharSet = CharSet.Ansi, BestFitMapping = false, ThrowOnUnmappableChar = true)]
        internal static extern int Chown(string pathname, uint owner, uint group);
    }
}
