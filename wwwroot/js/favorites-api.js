// 공용 즐겨찾기 API 호출과 카드 키를 한곳에 둔다.
export function readToken() {
  return document.querySelector("[data-antiforgery-token] input")?.value ?? "";
}

export function favoriteKey(platform, channelId) {
  return `${platform}:${channelId}`;
}

export async function listFavorites() {
  const response = await fetch("/api/favorites", { headers: { Accept: "application/json" } });
  if (!response.ok) {
    throw new Error("favorites unavailable");
  }

  return response.json();
}

async function requestFavorite(platform, channelId, suffix, options, errorMessage) {
  const url = `/api/favorites/${encodeURIComponent(platform)}/${encodeURIComponent(channelId)}${suffix}`;
  const response = await fetch(url, options);
  if (!response.ok) {
    throw new Error(errorMessage);
  }
}

export function setFavoriteCategory(token, platform, channelId, category) {
  return requestFavorite(
    platform,
    channelId,
    "/category",
    {
      method: "PUT",
      headers: {
        "Content-Type": "application/json",
        RequestVerificationToken: token,
      },
      body: JSON.stringify({ category }),
    },
    "category update failed",
  );
}

export function toggleFavorite(token, platform, channelId, removing) {
  return requestFavorite(
    platform,
    channelId,
    "",
    {
      method: removing ? "DELETE" : "PUT",
      headers: { RequestVerificationToken: token },
    },
    "favorite update failed",
  );
}
