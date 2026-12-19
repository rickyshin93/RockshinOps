import { useState } from "react";

export function MenuBarIcon({ image, name, size }: { image: string; name: string; size: 20 | 24 }) {
  const [failedImage, setFailedImage] = useState<string | null>(null);
  return image && image !== failedImage
    ? <img src={image} alt={name} style={{ height: size }} draggable={false} onError={() => setFailedImage(image)} />
    : <svg className="menu-icon-placeholder" viewBox="0 0 24 24" style={{ width: size, height: size }} fill="none" stroke="currentColor" strokeWidth="1.5" strokeDasharray="3 2" aria-hidden="true"><rect x="4" y="4" width="16" height="16" rx="4" /></svg>;
}
