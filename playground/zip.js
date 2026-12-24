// Makes a zip file without compression.
const table = Uint32Array.from({ length: 256 }, (_, n) => {
  for (let i = 0; i < 8; i++) n = n & 1 ? (n >>> 1) ^ 0xedb88320 : n >>> 1;
  return n;
});

function checksum(bytes) {
  let c = -1;
  for (const b of bytes) c = table[(c ^ b) & 255] ^ (c >>> 8);
  return ~c >>> 0;
}

// Writes numbers of the given sizes in bytes: [2, 7], [4, 80], ...
function record(...fields) {
  const out = new DataView(new ArrayBuffer(fields.reduce((n, [size]) => n + size, 0)));
  let at = 0;
  for (const [size, value] of fields) {
    if (size === 2) out.setUint16(at, value, true);
    else out.setUint32(at, value, true);
    at += size;
  }
  return out;
}

// files: { name, data } with words or bytes. Gives a Blob.
export function zip(files) {
  const now = new Date();
  const time = (now.getHours() << 11) | (now.getMinutes() << 5) | (now.getSeconds() >> 1);
  const date = ((now.getFullYear() - 1980) << 9) | ((now.getMonth() + 1) << 5) | now.getDate();
  const parts = [], list = [];
  let at = 0, listed = 0;
  for (const file of files) {
    const name = new TextEncoder().encode(file.name);
    const data = typeof file.data === "string" ? new TextEncoder().encode(file.data) : file.data;
    // The version, UTF-8 names, no compression, and so on.
    const about = [[2, 20], [2, 0x800], [2, 0], [2, time], [2, date], [4, checksum(data)], [4, data.length], [4, data.length], [2, name.length], [2, 0]];
    parts.push(record([4, 0x04034b50], ...about), name, data);
    list.push(record([4, 0x02014b50], [2, 20], ...about, [2, 0], [2, 0], [2, 0], [4, 0], [4, at]), name);
    at += 30 + name.length + data.length;
    listed += 46 + name.length;
  }
  const end = record([4, 0x06054b50], [2, 0], [2, 0], [2, files.length], [2, files.length], [4, listed], [4, at], [2, 0]);
  return new Blob([...parts, ...list, end], { type: "application/zip" });
}
