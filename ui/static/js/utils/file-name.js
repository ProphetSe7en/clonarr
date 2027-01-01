// Download file names. A shared file is named after its profile as the user
// wrote it (capitals, spaces and brackets kept), so "SQP-TV (WEB-1080p)"
// downloads as "SQP-TV (WEB-1080p).json". Only what file systems refuse is
// taken out. Import recognises a file by what is in it, not by its name.

// Characters Windows, macOS or Linux refuse in a file name, and control
// characters.
const UNSAFE = /[\/\\:*?"<>|\u0000-\u001f\u007f]/g;

export function downloadFileName(name, fallback = 'clonarr') {
  let base = String(name || '').replace(UNSAFE, ' ').replace(/\s+/g, ' ').trim();
  // Windows drops trailing dots and spaces, and a name of only dots is not
  // a file name at all.
  base = base.replace(/[. ]+$/, '');
  if (base.length > 120) base = base.slice(0, 120).replace(/[. ]+$/, '');
  if (!base || /^\.+$/.test(base)) base = fallback;
  return base + '.json';
}
