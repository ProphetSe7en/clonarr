// Copy text to the system clipboard. Returns a Promise<boolean> so
// callers can show success / failure UI. Two paths:
//   1. navigator.clipboard.writeText — modern, works on HTTPS and on
//      localhost over HTTP. Tried first.
//   2. execCommand('copy') fallback, for plain HTTP over LAN, where
//      clipboard API is rejected. Inside an open dialog the textarea goes
//      in the dialog: its focus trap pulls focus back from anything outside
//      it, and a textarea without focus copies nothing. Outside a dialog it
//      goes on documentElement (above body), clear of `inert` regions.
//      When the textarea still does not get focus, the copy counts as
//      failed, so the caller does not say Copied for an empty clipboard.
//      Selection state is also saved + restored so the user's text
//      selection inside the modal isn't clobbered by the copy.
export async function copyToClipboard(text) {
  if (text == null) return false;
  if (navigator.clipboard && window.isSecureContext) {
    try {
      await navigator.clipboard.writeText(String(text));
      return true;
    } catch (_) { /* fall through to execCommand path */ }
  }
  const ta = document.createElement('textarea');
  ta.value = String(text);
  ta.setAttribute('readonly', '');
  ta.style.position = 'fixed';
  ta.style.top = '0';
  ta.style.left = '0';
  ta.style.opacity = '0';
  ta.style.pointerEvents = 'none';
  // documentElement, not body — body becomes inert when a focus-trapped
  // modal is open, and inert ancestors prevent execCommand('copy') from
  // reading the selection.
  const active = document.activeElement;
  // The dialog the focus is in, else the last open one (a click on text in
  // the dialog, or Safari not focusing a clicked button, leaves focus on
  // body).
  const visible = [...document.querySelectorAll('[aria-modal="true"]')].filter(el => el.offsetParent !== null || el.getClientRects().length);
  const host = (active && active.closest && active.closest('[aria-modal="true"], [role="dialog"]')) || visible[visible.length - 1] || document.documentElement;
  host.appendChild(ta);
  const prevSelection = document.getSelection();
  const savedRanges = [];
  if (prevSelection) {
    for (let i = 0; i < prevSelection.rangeCount; i++) savedRanges.push(prevSelection.getRangeAt(i).cloneRange());
  }
  let ok = false;
  try {
    ta.focus({ preventScroll: true });
    ta.select();
    ok = document.activeElement === ta && document.execCommand('copy');
  } catch (_) { ok = false; }
  ta.remove();
  // Give focus back to what had it (the Copy button), so a keyboard user
  // keeps their place in the dialog.
  if (active && active !== document.body && typeof active.focus === 'function') {
    try { active.focus({ preventScroll: true }); } catch (_) { /* gone */ }
  }
  if (prevSelection) {
    prevSelection.removeAllRanges();
    for (const r of savedRanges) prevSelection.addRange(r);
  }
  return ok;
}
