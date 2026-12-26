import test from "node:test";
import assert from "node:assert/strict";
import {
  DEFAULT_CATEGORY,
  groupFavorites,
  removeFromList,
  renameInList,
  reorderList,
  sortCategories,
  sortCategoryItems,
} from "../../wwwroot/js/favorites-model.js";

test("groupFavorites and sortCategories keep default first and honor saved order", () => {
  const favs = [
    { platform: "chzzk", channelId: "c1", streamerName: "B", status: "live", viewerCount: 50, category: "게임" },
    { platform: "soop", channelId: "s1", streamerName: "A", status: "offline", category: "" },
  ];
  const { grouped, allCategories } = groupFavorites(favs, ["버튜버", "게임"]);
  assert.equal(grouped[DEFAULT_CATEGORY].length, 1);
  assert.equal(grouped["버튜버"].length, 0);

  assert.deepEqual(sortCategories(allCategories, []), ["기본", "게임", "버튜버"]);
  assert.deepEqual(sortCategories(allCategories, ["버튜버", "기본"]), ["버튜버", "기본", "게임"]);
});

test("sortCategoryItems puts live by viewerCount desc then offline by name", () => {
  const items = [
    { streamerName: "Charlie", status: "offline" },
    { streamerName: "Alpha", status: "live", viewerCount: 100 },
    { streamerName: "Bravo", status: "live", viewerCount: 300 },
    { streamerName: "Delta", status: "offline" },
  ];
  const sorted = sortCategoryItems(items);
  assert.deepEqual(
    sorted.map((x) => x.streamerName),
    ["Bravo", "Alpha", "Charlie", "Delta"],
  );
});

test("reorderList, renameInList, and removeFromList update lists immutably", () => {
  assert.deepEqual(reorderList(["기본", "게임", "버튜버"], "버튜버", "게임"), ["기본", "버튜버", "게임"]);
  assert.equal(reorderList(["기본", "게임"], "없는것", "게임"), null);
  assert.deepEqual(renameInList(["게임", "버튜버", "FPS"], "게임", "버튜버"), ["버튜버", "FPS"]);
  assert.deepEqual(removeFromList(["기본", "게임", "버튜버"], "게임"), ["기본", "버튜버"]);
});
