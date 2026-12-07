# Background installations require a GUI-subsystem executable. Hiding a window
# after a console process starts is not equivalent to avoiding its creation.
function Assert-TendrilGuiExecutable([string]$Path) {
    $stream = [IO.File]::Open($Path, [IO.FileMode]::Open, [IO.FileAccess]::Read, [IO.FileShare]::Read)
    $reader = New-Object IO.BinaryReader($stream)
    try {
        if ($stream.Length -lt 64 -or $reader.ReadUInt16() -ne 0x5a4d) { throw 'Invalid Windows executable: missing DOS header' }
        $stream.Position = 0x3c
        $pe = [int64]$reader.ReadUInt32()
        if ($pe -lt 64 -or $pe -gt $stream.Length - 24) { throw 'Invalid Windows executable: missing PE header' }
        $stream.Position = $pe
        if ($reader.ReadUInt32() -ne 0x4550) { throw 'Invalid Windows executable: missing PE signature' }
        $stream.Position = $pe + 20
        $optionalSize = $reader.ReadUInt16()
        $characteristics = $reader.ReadUInt16()
        if (($characteristics -band 0x0002) -eq 0 -or ($characteristics -band 0x2000) -ne 0) { throw 'A Windows executable, not a DLL, is required' }
        $optional = $pe + 24
        if ($optionalSize -lt 70 -or $optionalSize -gt $stream.Length - $optional) { throw 'Invalid Windows executable: truncated optional header' }
        $stream.Position = $optional
        $magic = $reader.ReadUInt16()
        if ($magic -ne 0x10b -and $magic -ne 0x20b) { throw 'Invalid Windows executable: unsupported PE optional header' }
        # Subsystem has the same offset in PE32 and PE32+ optional headers.
        $stream.Position = $optional + 68
        if ($reader.ReadUInt16() -ne 2) { throw 'A GUI-subsystem executable is required for background operation; rebuild with scripts/build-windows.ps1' }
    }
    finally {
        $reader.Dispose()
        $stream.Dispose()
    }
}
