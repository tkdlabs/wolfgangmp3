# Reverse engineering a $20 MP3 player and fixing its album/playlist indexing.

I recently bought a cheap MP3 player on Walmart to use it during my runs. I thought the phone is heavy and also wanted to feel like in the old days where you could just listen to music and have a 30-60 minutes of time completely free from notifications and distractions. I went online shopping and was shocked how much money buys you today, $20 for MP3 player that weighs 30 grams, is 1 inch small and even comes with 64GB memory card. It simply can't be true... which kinda was.

When I was buying it before even getting my hands on it, I already had plans. It would be similar to my R36s console, wanted to see if I could at least create a sync workflow that would be owned by me: getting the selected podcasts, and music to the device, and creating playlists/album/navigation set up on the fly as I want it. For example, I could use static / most-recent / LLM suggested podcasts/playlists to automatically be populated there.

Since I didn't know anything about that device, it was a bet. But $20 bet, I could afford and have some fun even if it doesn't work out.

The device:
  - Headphones (better than airplane headphones, but nothing to write home about)
  - Charger cable
  - MP3 player, with 64GB card inside (turns out it's 62GB)

Can:
  - Play M4A, MP3, FLAC, WMA (lossless), APE, AAC etc.
  - Bluetooth support (airpods worked!)
  - 6-12 hours battery life (not confirmed as I don't listen on it that long) (6h bluetooth, 12h wired jack)
  - FM radio
  - Voice Recording (although terrible quality)
  - Photos lol

But as soon as I got it, I noticed that it has quirks. The library didn't sync when I copied an album. Later I learned what was causing it. I looked at the SD CARD contents. It had a few interesting files:

MUSIC.LIB
EBOOK.LIB
M3U.LIB
AUDIBLE.LIB
PICTURE.LIB
VIDEO.LIB
USERPL1.PL
USERPL2.PL
USERPL3.PL


