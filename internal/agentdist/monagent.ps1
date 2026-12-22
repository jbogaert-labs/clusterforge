# ClusterForge monitoring agent for Windows (cf-monagent): downloads the
# agent from your ClusterForge, checks its SHA-256 and the minisign signature
# of the agent manifest, and installs it as the service
# "ClusterForge Monitoring Agent".
#
# In PowerShell as administrator (ClusterForge shows this command under
# Monitoring -> Hosts -> Windows agent; the key of the host is asked for
# separately, so it does not end up in the PowerShell history):
#   $env:CF_MON_SERVER='https://clusterforge.example'
#   irm https://clusterforge.example/install/monagent.ps1 | iex
#
# Options, as environment variables:
#   CF_MON_SERVER       address of ClusterForge (required)
#   CF_MON_KEY          key of this host; asked for when empty
#   CF_MON_PUBKEY       minisign public key (RW...) the agent must be signed
#                       with. Default: the key of your server, or of the
#                       release this script came from.
#   CF_MON_FINGERPRINT  sha256//... key pin of ClusterForge's own HTTPS
#                       listener (port 8443, self-signed): only that key is
#                       trusted for the downloads.
#   CF_MON_SKIP_SIGNATURE=1  only check the SHA-256 (not recommended)
$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'

# Filled in by the server and by the release workflow.
$CfPubkeyDefault = ''

$server = "$env:CF_MON_SERVER".Trim().TrimEnd('/')
if (-not $server) { throw 'Set $env:CF_MON_SERVER to the address of ClusterForge, such as https://clusterforge.example' }
if ($server -notmatch '^https?://[^/\s]+$') { throw "CF_MON_SERVER must be http(s)://host[:port] without a path: $server" }
$pubkey = if ($env:CF_MON_PUBKEY) { "$env:CF_MON_PUBKEY".Trim() } else { $CfPubkeyDefault }
$pubkeyGiven = [bool]$env:CF_MON_PUBKEY
$pin = "$env:CF_MON_FINGERPRINT".Trim()
if ($pin) {
    if ($pin.StartsWith('sha256//')) { $pin = $pin.Substring(8) }
    if ($pin -notmatch '^[A-Za-z0-9+/]{43}=$') { throw 'CF_MON_FINGERPRINT must be a key pin such as sha256//AbC...= (Settings -> Agent address)' }
    if (-not $server.StartsWith('https://')) { throw 'CF_MON_FINGERPRINT needs an https:// address for CF_MON_SERVER' }
}
if ($server.StartsWith('http://')) {
    Write-Warning "Plain HTTP: the agent and the key of this host cross the network unprotected. Use https:// (port 8443 with CF_MON_FINGERPRINT, or a reverse proxy with TLS) unless this network is trusted."
}
$testOnly = $env:CF_MON_TEST -eq '1' # tests only: no admin or Windows checks, nothing installed
if (-not $testOnly) {
    $admin = ([Security.Principal.WindowsPrincipal][Security.Principal.WindowsIdentity]::GetCurrent()).IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)
    if (-not $admin) { throw 'Run PowerShell as administrator' }
    if (-not [Environment]::Is64BitOperatingSystem) { throw 'cf-monagent needs 64-bit Windows' }
}

# Signature check (minisign: Ed25519 over BLAKE2b-512) and the key pin of
# the HTTPS listener, in C#: Windows PowerShell 5.1 and PowerShell 7 have no
# Ed25519 of their own.
if (-not ('CfMon.Verify' -as [type])) {
    $refs = @('System.Net.Http')
    if ($PSVersionTable.PSEdition -ne 'Core') { $refs += 'System.Numerics' } else { $refs += 'System.Runtime.Numerics'; $refs += 'System.Security.Cryptography'; $refs += 'System.Net.Primitives' }
    Add-Type -ReferencedAssemblies $refs -TypeDefinition @'
using System;
using System.Numerics;
using System.Security.Cryptography;
using System.Security.Cryptography.X509Certificates;

namespace CfMon {
public static class Verify {
    static readonly ulong[] IV = {
        0x6a09e667f3bcc908UL, 0xbb67ae8584caa73bUL, 0x3c6ef372fe94f82bUL, 0xa54ff53a5f1d36f1UL,
        0x510e527fade682d1UL, 0x9b05688c2b3e6c1fUL, 0x1f83d9abfb41bd6bUL, 0x5be0cd19137e2179UL };
    static readonly byte[,] S = {
        {0,1,2,3,4,5,6,7,8,9,10,11,12,13,14,15}, {14,10,4,8,9,15,13,6,1,12,0,2,11,7,5,3},
        {11,8,12,0,5,2,15,13,10,14,3,6,7,1,9,4}, {7,9,3,1,13,12,11,14,2,6,5,10,4,0,15,8},
        {9,0,5,7,2,4,10,15,14,1,11,12,6,8,3,13}, {2,12,6,10,0,11,8,3,4,13,7,5,15,14,1,9},
        {12,5,1,15,14,13,4,10,0,7,6,3,9,2,8,11}, {13,11,7,14,12,1,3,9,5,0,15,4,8,6,2,10},
        {6,15,14,9,11,3,0,8,12,2,13,7,1,4,10,5}, {10,2,8,4,7,6,1,5,15,11,9,14,3,12,13,0} };

    static ulong R(ulong x, int n) { return (x >> n) | (x << (64 - n)); }

    // Blake2b512 is BLAKE2b with a 64-byte digest and no key.
    public static byte[] Blake2b512(byte[] m) {
        ulong[] h = (ulong[])IV.Clone();
        h[0] ^= 0x01010040UL;
        int blocks = Math.Max(1, (m.Length + 127) / 128);
        ulong[] v = new ulong[16];
        ulong[] w = new ulong[16];
        for (int b = 0; b < blocks; b++) {
            byte[] blk = new byte[128];
            int off = b * 128;
            int n = Math.Min(128, m.Length - off);
            if (n > 0) Array.Copy(m, off, blk, 0, n);
            for (int i = 0; i < 16; i++) w[i] = BitConverter.ToUInt64(blk, i * 8);
            bool last = b == blocks - 1;
            ulong t = (ulong)(last ? m.Length : off + 128);
            for (int i = 0; i < 8; i++) { v[i] = h[i]; v[i + 8] = IV[i]; }
            v[12] ^= t;
            if (last) v[14] = ~v[14];
            for (int r = 0; r < 12; r++) {
                int s = r % 10;
                G(v, 0, 4, 8, 12, w[S[s, 0]], w[S[s, 1]]);
                G(v, 1, 5, 9, 13, w[S[s, 2]], w[S[s, 3]]);
                G(v, 2, 6, 10, 14, w[S[s, 4]], w[S[s, 5]]);
                G(v, 3, 7, 11, 15, w[S[s, 6]], w[S[s, 7]]);
                G(v, 0, 5, 10, 15, w[S[s, 8]], w[S[s, 9]]);
                G(v, 1, 6, 11, 12, w[S[s, 10]], w[S[s, 11]]);
                G(v, 2, 7, 8, 13, w[S[s, 12]], w[S[s, 13]]);
                G(v, 3, 4, 9, 14, w[S[s, 14]], w[S[s, 15]]);
            }
            for (int i = 0; i < 8; i++) h[i] ^= v[i] ^ v[i + 8];
        }
        byte[] o = new byte[64];
        for (int i = 0; i < 8; i++) Array.Copy(BitConverter.GetBytes(h[i]), 0, o, i * 8, 8);
        return o;
    }

    static void G(ulong[] v, int a, int b, int c, int d, ulong x, ulong y) {
        unchecked {
            v[a] = v[a] + v[b] + x; v[d] = R(v[d] ^ v[a], 32);
            v[c] = v[c] + v[d]; v[b] = R(v[b] ^ v[c], 24);
            v[a] = v[a] + v[b] + y; v[d] = R(v[d] ^ v[a], 16);
            v[c] = v[c] + v[d]; v[b] = R(v[b] ^ v[c], 63);
        }
    }

    // Ed25519 verification (RFC 8032) with BigInteger.
    static readonly BigInteger P = BigInteger.Pow(2, 255) - 19;
    static readonly BigInteger L = BigInteger.Pow(2, 252) + BigInteger.Parse("27742317777372353535851937790883648493");
    static readonly BigInteger D = Mod(-121665 * Inv(121666));
    static readonly BigInteger I = BigInteger.ModPow(2, (P - 1) / 4, P);
    static readonly BigInteger[] B = Point(
        BigInteger.Parse("15112221349535400772501151409588531511454012693041857206046113283949847762202"),
        BigInteger.Parse("46316835694926478169428394003475163141307993866256225615783033603165251855960"));

    static BigInteger Mod(BigInteger x) { x %= P; return x.Sign < 0 ? x + P : x; }
    static BigInteger Inv(BigInteger x) { return BigInteger.ModPow(x, P - 2, P); }
    static BigInteger[] Point(BigInteger x, BigInteger y) { return new BigInteger[] { x, y, 1, Mod(x * y) }; }

    static BigInteger[] Add(BigInteger[] p, BigInteger[] q) {
        BigInteger a = Mod((p[1] - p[0]) * (q[1] - q[0]));
        BigInteger b = Mod((p[1] + p[0]) * (q[1] + q[0]));
        BigInteger c = Mod(p[3] * 2 * D * q[3]);
        BigInteger d = Mod(p[2] * 2 * q[2]);
        BigInteger e = b - a, f = d - c, g = d + c, h = b + a;
        return new BigInteger[] { Mod(e * f), Mod(g * h), Mod(f * g), Mod(e * h) };
    }

    static BigInteger[] Mul(BigInteger s, BigInteger[] p) {
        BigInteger[] q = new BigInteger[] { 0, 1, 1, 0 };
        while (s > 0) {
            if (!s.IsEven) q = Add(q, p);
            p = Add(p, p);
            s >>= 1;
        }
        return q;
    }

    static byte[] Encode(BigInteger[] p) {
        BigInteger zi = Inv(p[2]);
        BigInteger x = Mod(p[0] * zi), y = Mod(p[1] * zi);
        byte[] o = Le(y, 32);
        if (!x.IsEven) o[31] |= 0x80;
        return o;
    }

    static BigInteger[] Decode(byte[] s) {
        byte[] c = (byte[])s.Clone();
        int sign = c[31] >> 7;
        c[31] &= 0x7f;
        BigInteger y = FromLe(c);
        if (y >= P) return null;
        BigInteger x2 = Mod((y * y - 1) * Inv(D * y * y + 1));
        BigInteger x = BigInteger.ModPow(x2, (P + 3) / 8, P);
        if (Mod(x * x - x2) != 0) x = Mod(x * I);
        if (Mod(x * x - x2) != 0) return null;
        if (x.IsZero && sign == 1) return null;
        if ((int)(x % 2) != sign) x = P - x;
        return Point(x, y);
    }

    static BigInteger FromLe(byte[] b) {
        byte[] c = new byte[b.Length + 1];
        Array.Copy(b, c, b.Length);
        return new BigInteger(c);
    }

    static byte[] Le(BigInteger v, int n) {
        byte[] b = v.ToByteArray();
        byte[] o = new byte[n];
        Array.Copy(b, o, Math.Min(n, b.Length));
        return o;
    }

    public static bool Ed25519(byte[] pk, byte[] msg, byte[] sig) {
        if (pk.Length != 32 || sig.Length != 64) return false;
        BigInteger[] a = Decode(pk);
        byte[] rb = new byte[32]; Array.Copy(sig, 0, rb, 0, 32);
        byte[] sb = new byte[32]; Array.Copy(sig, 32, sb, 0, 32);
        BigInteger[] r = Decode(rb);
        BigInteger s = FromLe(sb);
        if (a == null || r == null || s >= L) return false;
        byte[] buf = new byte[64 + msg.Length];
        Array.Copy(rb, 0, buf, 0, 32);
        Array.Copy(pk, 0, buf, 32, 32);
        Array.Copy(msg, 0, buf, 64, msg.Length);
        byte[] hh;
        using (SHA512 sha = SHA512.Create()) { hh = sha.ComputeHash(buf); }
        BigInteger h = FromLe(hh) % L;
        byte[] left = Encode(Mul(s, B));
        byte[] right = Encode(Add(r, Mul(h, a)));
        for (int i = 0; i < 32; i++) if (left[i] != right[i]) return false;
        return true;
    }

    // Minisign checks a minisign signature file (both the signature and the
    // one over the trusted comment) for msg with the public key (RW...).
    // It returns null when valid, otherwise the reason.
    public static string Minisign(string pubkey, byte[] msg, string sigFile) {
        byte[] k;
        try { k = Convert.FromBase64String(pubkey.Trim()); } catch (FormatException) { return "invalid public key"; }
        if (k.Length != 42 || k[0] != (byte)'E' || k[1] != (byte)'d') return "invalid public key";
        string[] lines = sigFile.Replace("\r", "").TrimEnd('\n').Split('\n');
        if (lines.Length < 4 || !lines[2].StartsWith("trusted comment: ")) return "not a minisign signature";
        byte[] s, g;
        try { s = Convert.FromBase64String(lines[1].Trim()); g = Convert.FromBase64String(lines[3].Trim()); } catch (FormatException) { return "not a minisign signature"; }
        if (s.Length != 74 || g.Length != 64) return "not a minisign signature";
        for (int i = 0; i < 8; i++) if (s[2 + i] != k[2 + i]) return "signed with another key";
        byte[] pk = new byte[32]; Array.Copy(k, 10, pk, 0, 32);
        byte[] sig = new byte[64]; Array.Copy(s, 10, sig, 0, 64);
        byte[] data;
        if (s[0] == (byte)'E' && s[1] == (byte)'D') data = Blake2b512(msg);
        else if (s[0] == (byte)'E' && s[1] == (byte)'d') data = msg;
        else return "unknown signature algorithm";
        if (!Ed25519(pk, data, sig)) return "signature does not match";
        byte[] tc = System.Text.Encoding.UTF8.GetBytes(lines[2].Substring(17));
        byte[] gm = new byte[64 + tc.Length];
        Array.Copy(sig, gm, 64);
        Array.Copy(tc, 0, gm, 64, tc.Length);
        if (!Ed25519(pk, gm, g)) return "signature of the trusted comment does not match";
        return null;
    }

    // KeyPin is the sha256 of the certificate's SubjectPublicKeyInfo, base64,
    // as curl --pinnedpubkey and ClusterForge show it. Only P-256 keys, which
    // the HTTPS listener of ClusterForge uses; any other key never matches.
    public static string KeyPin(X509Certificate2 c) {
        byte[] spki;
        byte[] key = c.GetPublicKey();
        string oid = c.PublicKey.Oid.Value;
        if (oid == "1.2.840.10045.2.1" && key.Length == 65) {
            byte[] head = { 0x30, 0x59, 0x30, 0x13, 0x06, 0x07, 0x2a, 0x86, 0x48, 0xce, 0x3d, 0x02, 0x01, 0x06, 0x08, 0x2a, 0x86, 0x48, 0xce, 0x3d, 0x03, 0x01, 0x07, 0x03, 0x42, 0x00 };
            spki = new byte[head.Length + 65];
            Array.Copy(head, spki, head.Length);
            Array.Copy(key, 0, spki, head.Length, 65);
        } else {
            return "";
        }
        using (SHA256 sha = SHA256.Create()) { return Convert.ToBase64String(sha.ComputeHash(spki)); }
    }

    // Client gives an HttpClient that trusts only the key with pin (empty:
    // the normal certificate check).
    public static System.Net.Http.HttpClient Client(string pin) {
        System.Net.Http.HttpClientHandler h = new System.Net.Http.HttpClientHandler();
        if (!string.IsNullOrEmpty(pin)) {
            h.ServerCertificateCustomValidationCallback = delegate(System.Net.Http.HttpRequestMessage m, X509Certificate2 c, X509Chain ch, System.Net.Security.SslPolicyErrors e) {
                return c != null && KeyPin(c) == pin;
            };
        }
        System.Net.Http.HttpClient client = new System.Net.Http.HttpClient(h);
        client.Timeout = TimeSpan.FromMinutes(5);
        return client;
    }
}
}
'@
}

$http = [CfMon.Verify]::Client($pin)
function Get-Bytes([string]$url) {
    $r = $http.GetAsync($url).GetAwaiter().GetResult()
    if (-not $r.IsSuccessStatusCode) { throw "$url answered $([int]$r.StatusCode)" }
    return $r.Content.ReadAsByteArrayAsync().GetAwaiter().GetResult()
}
function Get-Text([string]$url) { return [Text.Encoding]::UTF8.GetString((Get-Bytes $url)) }

$name = 'cf-monagent-windows-amd64.exe'
$tmp = Join-Path ([IO.Path]::GetTempPath()) ('cf-monagent-' + [guid]::NewGuid().ToString() + '.exe')

Write-Host "Downloading cf-monagent from $server"
[IO.File]::WriteAllBytes($tmp, (Get-Bytes "$server/downloads/$name"))
try {
    $want = ((Get-Text "$server/downloads/$name.sha256").Trim() -split '\s+')[0].ToLowerInvariant()
    $have = (Get-FileHash -Algorithm SHA256 -LiteralPath $tmp).Hash.ToLowerInvariant()
    if ($want -ne $have) { throw "SHA-256 of the download does not match ($have); not installed" }

    if ($env:CF_MON_SKIP_SIGNATURE -eq '1') {
        Write-Warning 'Signature NOT checked (CF_MON_SKIP_SIGNATURE=1); only the SHA-256'
    } else {
        $manifest = $null
        try {
            $manifest = Get-Bytes "$server/downloads/cf-agent.manifest"
            $sigFile = Get-Text "$server/downloads/cf-agent.manifest.minisig"
        } catch { $manifest = $null }
        if ($null -eq $manifest) {
            if ($pubkeyGiven) { throw 'This server offers no signed agent, and CF_MON_PUBKEY requires one; not installed' }
            Write-Warning 'This server offers no signed agent (own build without a key); only the SHA-256 was checked'
        } else {
            if (-not $pubkey) { throw 'The server signs its agents, but no public key is known; set $env:CF_MON_PUBKEY' }
            $why = [CfMon.Verify]::Minisign($pubkey, $manifest, $sigFile)
            if ($why) { throw "Signature of the agent manifest is NOT valid for key ${pubkey}: $why; not installed" }
            $signed = $null
            $version = $null
            foreach ($line in ([Text.Encoding]::UTF8.GetString($manifest) -split "`n")) {
                $f = $line.Trim() -split '\s+'
                if ($f.Count -eq 3 -and $f[0] -eq 'sha256' -and $f[2] -eq $name) { $signed = $f[1].ToLowerInvariant() }
                if ($f.Count -eq 2 -and $f[0] -eq 'version') { $version = $f[1] }
            }
            if ($signed -ne $have) { throw "$name is not (like this) in the signed manifest; not installed" }
            Write-Host "Signature valid: cf-monagent $version"
        }
    }
} catch {
    Remove-Item -LiteralPath $tmp -Force -ErrorAction SilentlyContinue
    throw
}

if ($testOnly) {
    Remove-Item -LiteralPath $tmp -Force
    Write-Host 'Test run: verified, nothing installed'
    return
}

# The key of the host: from the environment, or asked for, so it does not
# end up in the PowerShell history.
$key = "$env:CF_MON_KEY".Trim()
if (-not $key) {
    $sec = Read-Host -AsSecureString 'Key of this host (cfm_..., ClusterForge: Monitoring -> Hosts -> Windows agent)'
    $key = [Runtime.InteropServices.Marshal]::PtrToStringBSTR([Runtime.InteropServices.Marshal]::SecureStringToBSTR($sec))
}
if ($key -notmatch '^cfm_[A-Za-z0-9_-]+$') {
    Remove-Item -LiteralPath $tmp -Force
    throw 'That is not a host key (cfm_...)'
}

$dir = Join-Path $env:ProgramFiles 'ClusterForge'
$exe = Join-Path $dir 'cf-monagent.exe'
New-Item -ItemType Directory -Force -Path $dir | Out-Null
if (Get-Service -Name 'cf-monagent' -ErrorAction SilentlyContinue) {
    Stop-Service -Name 'cf-monagent' -Force -ErrorAction SilentlyContinue
}
Move-Item -LiteralPath $tmp -Destination $exe -Force
$env:CF_MON_KEY = $key
# The agent trusts the same key pin as this script did.
if ($pin) { $env:CF_MON_PIN = $pin }
try {
    & $exe install -server $server
    $code = $LASTEXITCODE
} finally {
    Remove-Item Env:CF_MON_KEY -ErrorAction SilentlyContinue
    Remove-Item Env:CF_MON_PIN -ErrorAction SilentlyContinue
    $key = $null
}
if ($code -ne 0) { throw "cf-monagent install failed ($code)" }
& $exe version
