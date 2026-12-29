package wsscript

// ClaudeWelcomeScript sets hasCompletedOnboarding in .claude.json in the session's HOME, $1, when the key is absent, so
// an interactive Claude Code skips its welcome screens. The rest of the file keeps its bytes, and the file its mode. A
// file that is no JSON object, and anything that is no regular file, a link included, is left alone. The new content is
// written beside the file and renamed into place. perl and its JSON::PP are in the image (git needs perl), a Linux
// guest and macOS.
const ClaudeWelcomeScript = `
cd -- "$1" || exit 1
exec /usr/bin/perl -MFcntl -MJSON::PP -e '
  my ($file, $old, $mode) = (".claude.json", "{}\n", 0600);
  if (lstat $file) {
    exit 0 unless -f _;
    $mode = (lstat _)[2] & 07777;
    open(my $in, "<:raw", $file) or exit 0;
    local $/;
    $old = <$in>;
  }
  my $object = eval { decode_json($old) };
  exit 0 if ref $object ne "HASH" || exists $object->{hasCompletedOnboarding};
  my $rest = %$object ? "," : "";
  $old =~ s/\{/{"hasCompletedOnboarding":true$rest/;
  my $new = "$file.emu-new";
  unlink $new;
  sysopen(my $out, $new, O_WRONLY | O_CREAT | O_EXCL, 0600) or die "cannot write ~/$new: $!\n";
  binmode $out;
  print $out $old and chmod($mode, $out) and close $out and rename $new, $file or die "cannot write ~/$file: $!\n";
'
`
