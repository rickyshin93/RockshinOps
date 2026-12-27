import { useState } from "react";

export function MenuBarIcon({ image, name, size, pending }: { image: string; name: string; size: 20 | 24; pending: boolean }) {
  const [failedImage, setFailedImage] = useState<string | null>(null);
  if (image && image !== failedImage) {
    return <img src={image} alt={name} style={{ height: size }} draggable={false} onError={() => setFailedImage(image)} />;
  }
  if (!pending || failedImage === image) {
    return <span>{Array.from(name).slice(0, 2).join("").toUpperCase()}</span>;
  }
  return <svg className="menu-icon-placeholder" viewBox="0 0 24 24" style={{ width: size, height: size }} fill="none" stroke="currentColor" strokeWidth="1.5" strokeDasharray="3 2" aria-hidden="true"><rect x="4" y="4" width="16" height="16" rx="4" /></svg>;
}
