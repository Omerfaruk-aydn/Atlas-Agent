// An image that is only decoded and loaded once it comes near the viewport.
// Chat history holds base64 pictures that stay in the message data; without
// this, every mounted turn decodes its bitmap at mount time even when it is
// far off screen. The element itself is always present so layout, alt text
// and CSS boxes stay the same while it waits.

import { useEffect, useRef, useState, type ImgHTMLAttributes } from "react";

const MARGIN = "400px";

export function LazyImage({ src, ...rest }: ImgHTMLAttributes<HTMLImageElement> & { src: string }) {
  const ref = useRef<HTMLImageElement>(null);
  const [shown, setShown] = useState(false);

  useEffect(() => {
    if (shown) return;
    const el = ref.current;
    if (!el) return;
    if (typeof IntersectionObserver === "undefined") {
      setShown(true);
      return;
    }
    const observer = new IntersectionObserver(
      (entries) => {
        if (entries.some((entry) => entry.isIntersecting)) {
          setShown(true);
          observer.disconnect();
        }
      },
      { rootMargin: MARGIN },
    );
    observer.observe(el);
    return () => observer.disconnect();
  }, [shown]);

  return <img ref={ref} {...rest} src={shown ? src : undefined} data-lazy={!shown || undefined} loading="lazy" decoding="async" />;
}
