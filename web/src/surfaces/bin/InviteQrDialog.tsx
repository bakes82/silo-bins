import {
  Check,
  Copy,
  Download,
  ExternalLink,
  Image as ImageIcon,
  MessageSquareShare,
  Printer,
  QrCode,
} from "lucide-react";
import QRCode from "qrcode";
import { useEffect, useState } from "react";
import { toast } from "sonner";

import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";

export interface InviteQrDialogProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  title: string;
  subtitle?: string;
  url: string;
  code?: string;
  binName?: string;
}

function escapeHtml(raw: string): string {
  return raw
    .replaceAll("&", "&amp;")
    .replaceAll("<", "&lt;")
    .replaceAll(">", "&gt;")
    .replaceAll('"', "&quot;")
    .replaceAll("'", "&#39;");
}

function safeDownloadFilename(code?: string): string {
  const slug = (code || "invite")
    .toLowerCase()
    .replace(/[^a-z0-9_-]+/g, "-")
    .replace(/^-+|-+$/g, "");
  return `bin-${slug || "invite"}-qr.png`;
}

export function InviteQrDialog({
  open,
  onOpenChange,
  title,
  subtitle,
  url,
  code,
  binName,
}: InviteQrDialogProps) {
  const [qrDataUrl, setQrDataUrl] = useState("");
  const [copiedKind, setCopiedKind] = useState<"link" | "message" | "image" | null>(null);

  useEffect(() => {
    if (!open || !url) {
      setQrDataUrl("");
      setCopiedKind(null);
      return;
    }
    let cancelled = false;
    QRCode.toDataURL(url, {
      width: 260,
      margin: 2,
      color: { dark: "#09090b", light: "#ffffff" },
    })
      .then((dataUrl) => {
        if (!cancelled) setQrDataUrl(dataUrl);
      })
      .catch(() => {
        if (!cancelled) setQrDataUrl("");
      });
    return () => {
      cancelled = true;
    };
  }, [open, url]);

  function markCopied(kind: "link" | "message" | "image") {
    setCopiedKind(kind);
    window.setTimeout(() => {
      setCopiedKind((curr) => (curr === kind ? null : curr));
    }, 2000);
  }

  async function handleCopyLink() {
    try {
      await navigator.clipboard.writeText(url);
      markCopied("link");
      toast.success("Copied shareable invite link to clipboard.");
    } catch {
      toast.error("Could not access clipboard.");
    }
  }

  async function handleCopyInviteMessage() {
    const lines = [
      binName ? `You're invited to join ${binName} on Silo!` : "You're invited to join Silo!",
      `Sign-up link: ${url}`,
      ...(code ? [`Invite code: ${code}`] : []),
    ];
    try {
      await navigator.clipboard.writeText(lines.join("\n"));
      markCopied("message");
      toast.success("Copied formatted invite message to clipboard.");
    } catch {
      toast.error("Could not access clipboard.");
    }
  }

  async function handleCopyQrImage() {
    if (!qrDataUrl) return;
    try {
      const resp = await fetch(qrDataUrl);
      const blob = await resp.blob();
      if (typeof ClipboardItem !== "undefined" && navigator.clipboard?.write) {
        await navigator.clipboard.write([new ClipboardItem({ [blob.type || "image/png"]: blob })]);
        markCopied("image");
        toast.success("Copied QR code image — paste it straight into chat or email.");
        return;
      }
      toast.info("Image clipboard isn't supported in this browser — use Download QR instead.");
    } catch {
      toast.info("Browser blocked copying image — use Download QR to save the PNG.");
    }
  }

  function handlePrint() {
    const printWin = window.open("", "_blank", "width=540,height=700");
    if (!printWin) {
      toast.error("Pop-up blocked — allow pop-ups for this site to print the QR code.");
      return;
    }
    const qrHtml = qrDataUrl
      ? `<img src="${qrDataUrl}" alt="Invite QR code" style="width:240px;height:240px;display:block;margin:0 auto;" />`
      : "";
    const codeHtml = code
      ? `<div class="code-pill">Invite Code: <span>${escapeHtml(code)}</span></div>`
      : "";

    printWin.document.open();
    printWin.document.write(`<!doctype html>
<html>
<head>
  <meta charset="utf-8" />
  <title>${escapeHtml(title)}</title>
  <style>
    * { box-sizing: border-box; }
    body {
      margin: 0;
      padding: 28px;
      font-family: -apple-system, BlinkMacSystemFont, "Segoe UI", Roboto, sans-serif;
      color: #09090b;
      background: #ffffff;
    }
    .card {
      max-width: 440px;
      margin: 0 auto;
      border: 2px solid #18181b;
      border-radius: 16px;
      padding: 24px;
      text-align: center;
    }
    .eyebrow {
      font-size: 11px;
      font-weight: 700;
      letter-spacing: 0.14em;
      text-transform: uppercase;
      color: #52525b;
    }
    h1 {
      margin: 8px 0 6px;
      font-size: 20px;
      line-height: 1.25;
    }
    .sub {
      margin: 0 0 18px;
      font-size: 13px;
      color: #52525b;
    }
    .qr-box {
      border: 1px solid #e4e4e7;
      border-radius: 12px;
      padding: 16px;
      display: inline-block;
      margin-bottom: 14px;
    }
    .code-pill {
      margin: 6px 0 10px;
      font-size: 13px;
      color: #3f3f46;
    }
    .code-pill span {
      font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
      font-weight: 700;
      font-size: 15px;
      background: #f4f4f5;
      padding: 3px 8px;
      border-radius: 6px;
      color: #09090b;
    }
    .url {
      margin-top: 8px;
      padding: 10px;
      border-radius: 8px;
      background: #f4f4f5;
      font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
      font-size: 11px;
      word-break: break-all;
      color: #18181b;
    }
    @media print {
      body { padding: 0; }
    }
  </style>
</head>
<body>
  <div class="card">
    <div class="eyebrow">${escapeHtml(binName ? `${binName} · Silo Bin Invite` : "Silo Bin Invite")}</div>
    <h1>${escapeHtml(title)}</h1>
    ${subtitle ? `<p class="sub">${escapeHtml(subtitle)}</p>` : ""}
    <div class="qr-box">${qrHtml}</div>
    ${codeHtml}
    <div class="url">${escapeHtml(url)}</div>
  </div>
  <script>
    window.addEventListener("load", function() {
      setTimeout(function() { window.print(); }, 150);
    });
  </script>
</body>
</html>`);
    printWin.document.close();
  }

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-xl">
        <DialogHeader>
          <DialogTitle className="flex items-center gap-2">
            <QrCode className="text-primary h-5 w-5 shrink-0" />
            <span className="truncate">{title}</span>
          </DialogTitle>
          {subtitle && <DialogDescription>{subtitle}</DialogDescription>}
        </DialogHeader>

        <div className="space-y-4">
          <div className="flex flex-col items-center justify-center gap-3 py-1">
            <div className="rounded-2xl bg-white p-3.5 shadow-sm">
              {qrDataUrl ? (
                <img
                  src={qrDataUrl}
                  alt={`QR code for ${title}`}
                  className="block h-[220px] w-[220px]"
                />
              ) : (
                <div className="flex h-[220px] w-[220px] items-center justify-center text-xs text-zinc-500">
                  Generating QR code...
                </div>
              )}
            </div>

            {code && (
              <Badge variant="secondary" className="px-3 py-1 font-mono text-xs font-semibold">
                Code: {code}
              </Badge>
            )}
          </div>

          <div className="space-y-1.5">
            <div className="text-muted-foreground text-[0.6875rem] font-semibold tracking-wider uppercase">
              Shareable Invite Link
            </div>
            <div className="border-border bg-surface/60 flex items-center gap-2 rounded-lg border px-3 py-2">
              <a
                href={url}
                target="_blank"
                rel="noopener noreferrer"
                className="text-primary hover:underline min-w-0 flex-1 break-all font-mono text-xs"
                title={url}
              >
                {url}
              </a>
              <div className="flex shrink-0 items-center gap-1">
                <Button
                  type="button"
                  size="xs"
                  variant="outline"
                  onClick={() => void handleCopyLink()}
                >
                  {copiedKind === "link" ? (
                    <Check className="h-3.5 w-3.5" />
                  ) : (
                    <Copy className="h-3.5 w-3.5" />
                  )}
                  {copiedKind === "link" ? "Copied" : "Copy"}
                </Button>
                <Button size="icon-xs" variant="ghost" asChild title="Open invite link in new tab">
                  <a
                    href={url}
                    target="_blank"
                    rel="noopener noreferrer"
                    aria-label="Open invite link in new tab"
                  >
                    <ExternalLink className="h-3.5 w-3.5" />
                  </a>
                </Button>
              </div>
            </div>
          </div>
        </div>

        <DialogFooter className="flex-wrap items-center justify-between gap-2 pt-2 sm:flex-row sm:justify-between">
          <div className="flex flex-wrap items-center gap-2">
            <Button
              type="button"
              size="sm"
              variant="outline"
              onClick={() => void handleCopyInviteMessage()}
            >
              {copiedKind === "message" ? (
                <Check className="h-3.5 w-3.5" />
              ) : (
                <MessageSquareShare className="h-3.5 w-3.5" />
              )}
              {copiedKind === "message" ? "Copied" : "Copy Invite"}
            </Button>
            <Button
              type="button"
              size="sm"
              variant="outline"
              disabled={!qrDataUrl}
              onClick={() => void handleCopyQrImage()}
            >
              {copiedKind === "image" ? (
                <Check className="h-3.5 w-3.5" />
              ) : (
                <ImageIcon className="h-3.5 w-3.5" />
              )}
              {copiedKind === "image" ? "Copied QR" : "Copy QR"}
            </Button>
            {qrDataUrl && (
              <Button type="button" size="sm" variant="outline" asChild>
                <a href={qrDataUrl} download={safeDownloadFilename(code)}>
                  <Download className="h-3.5 w-3.5" />
                  PNG
                </a>
              </Button>
            )}
            <Button
              type="button"
              size="sm"
              variant="secondary"
              onClick={handlePrint}
              disabled={!qrDataUrl}
            >
              <Printer className="h-3.5 w-3.5" />
              Print
            </Button>
          </div>
          <Button type="button" size="sm" onClick={() => onOpenChange(false)}>
            Close
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
