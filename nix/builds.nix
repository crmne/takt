# The builds a coordinator serves to machines of other kinds (a Mac's Linux VM needs takt-linux-arm64),
# from the same release archives as nix/package.nix. A release coordinator would fetch them from
# GitHub on first use (internal/coord/releasebin.go); from the store they need no network and stay
# pinned to the coordinator's version, and the Mac builds keep their signature.
{
  lib,
  stdenvNoCC,
  fetchurl,
  unzip,
}: let
  release = lib.importJSON ./release.json;
  # The files the coordinator serves (servedBuilds in internal/coord/releasebin.go), by the archive
  # member each comes from: a Windows zip holds takt.exe and the windowless takt-worker.exe.
  members = {
    x86_64-linux.takt = "takt-linux-amd64";
    aarch64-linux.takt = "takt-linux-arm64";
    x86_64-darwin.takt = "takt-darwin-amd64";
    aarch64-darwin.takt = "takt-darwin-arm64";
    x86_64-windows = {
      "takt.exe" = "takt-windows-amd64.exe";
      "takt-worker.exe" = "takt-worker-windows-amd64.exe";
    };
    aarch64-windows = {
      "takt.exe" = "takt-windows-arm64.exe";
      "takt-worker.exe" = "takt-worker-windows-arm64.exe";
    };
  };
  archives = lib.mapAttrs (system: _: fetchurl {inherit (release.${system}) url sha256;}) members;
  unpack = archive:
    if lib.hasSuffix ".zip" archive.name
    then "unzip -q ${archive} -d $TMPDIR/a"
    else "tar -xzf ${archive} -C $TMPDIR/a";
in
  stdenvNoCC.mkDerivation {
    pname = "takt-builds";
    inherit (release) version;
    dontUnpack = true;
    nativeBuildInputs = [unzip];
    dontConfigure = true;
    dontBuild = true;
    # Static programs, the Mac ones signed: stripping or patching them would break that.
    dontFixup = true;
    installPhase = ''
      runHook preInstall
      mkdir -p $out
      ${lib.concatStrings (lib.mapAttrsToList (system: archive: ''
          mkdir $TMPDIR/a
          ${unpack archive}
          ${lib.concatStrings (lib.mapAttrsToList (member: file: "install -m755 $TMPDIR/a/${member} $out/${file}\n") members.${system})}
          rm -r $TMPDIR/a
        '')
        archives)}
      # The coordinator keeps builds whose VERSION is its own (dropStaleBuilds).
      echo ${release.version} > $out/VERSION
      runHook postInstall
    '';
    passthru.files = lib.concatMap lib.attrValues (lib.attrValues members) ++ ["VERSION"];
    meta = {
      description = "Takt's release builds for every platform, as a coordinator serves them";
      homepage = "https://takt.now";
      license = lib.licenses.agpl3Only;
      sourceProvenance = [lib.sourceTypes.binaryNativeCode];
    };
  }
