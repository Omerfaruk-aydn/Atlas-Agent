// The pictures an image_generate call made: the first one inline, every
// saved file with its size and the account that made it.

import { useMemo, useState } from "react";
import type { ToolResult } from "../../api/types";
import { t } from "../../lib/i18n";
import { IconFolder } from "../../primitives/icons";
import { LazyImage } from "../../primitives/LazyImage";

interface GeneratedImage {
  path: string;
  abs_path: string;
  mime: string;
  width: number;
  height: number;
  provider: string;
  account: string;
}

interface ImageMeta {
  prompt?: string;
  images?: GeneratedImage[];
  failed?: string[];
}

function parseMeta(metadata: string): ImageMeta {
  try {
    return (JSON.parse(metadata) as ImageMeta) ?? {};
  } catch {
    return {};
  }
}

export function GeneratedImages({ result }: { result: ToolResult }) {
  const meta = useMemo(() => parseMeta(result.metadata), [result.metadata]);
  const [zoomed, setZoomed] = useState(false);
  const images = meta.images ?? [];
  const src = result.data && result.mime_type?.startsWith("image/") ? `data:${result.mime_type};base64,${result.data}` : "";
  const first = images[0];

  return (
    <div className="generated-images">
      {src && (
        <button type="button" className="generated-image" data-zoomed={zoomed || undefined} aria-label={t("image.zoom")} onClick={() => setZoomed(!zoomed)}>
          <LazyImage src={src} alt={meta.prompt ?? ""} width={first?.width} height={first?.height} />
        </button>
      )}
      {images.map((img) => (
        <div key={img.path} className="generated-file">
          <span className="generated-path" title={img.abs_path}>
            {img.path}
          </span>
          <span className="generated-meta">
            {img.width}×{img.height} · {[img.provider, img.account].filter(Boolean).join(" · ")}
          </span>
          {window.atlas?.reveal && (
            <button type="button" className="icon-button" data-size="sm" aria-label={t("work.reveal")} title={t("work.reveal")} onClick={() => void window.atlas?.reveal(img.abs_path)}>
              <IconFolder />
            </button>
          )}
        </div>
      ))}
      {(meta.failed ?? []).map((f, i) => (
        <div key={i} className="generated-failed">
          {t("image.notMade")} {f}
        </div>
      ))}
    </div>
  );
}
