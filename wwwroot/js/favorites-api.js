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

async function apiRequest(url, method, token, body, errorMessage) {
  const headers = { RequestVerificationToken: token };
  const options = { method, headers };
  if (body !== undefined) {
    headers["Content-Type"] = "application/json";
    options.body = JSON.stringify(body);
  }
  const response = await fetch(url, options);
  if (!response.ok) {
    throw new Error(errorMessage);
  }
}

export function setFavoriteCategory(token, platform, channelId, category) {
  const url = `/api/favorites/${encodeURIComponent(platform)}/${encodeURIComponent(channelId)}/category`;
  return apiRequest(url, "PUT", token, { category }, "category update failed");
}

export function toggleFavorite(token, platform, channelId, removing) {
  const url = `/api/favorites/${encodeURIComponent(platform)}/${encodeURIComponent(channelId)}`;
  return apiRequest(url, removing ? "DELETE" : "PUT", token, undefined, "favorite update failed");
}

export function renameFavoriteCategory(token, oldCategory, name) {
  return apiRequest(`/api/favorites/categories/${encodeURIComponent(oldCategory)}`, "PUT", token, { name }, "category rename failed");
}

export function deleteFavoriteCategory(token, category) {
  return apiRequest(`/api/favorites/categories/${encodeURIComponent(category)}`, "DELETE", token, undefined, "category delete failed");
}
