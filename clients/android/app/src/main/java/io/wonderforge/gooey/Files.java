package io.wonderforge.gooey;

import java.io.ByteArrayOutputStream;
import java.io.File;
import java.io.FileInputStream;
import java.io.FileNotFoundException;
import java.io.IOException;
import java.io.InputStream;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.Comparator;
import java.util.List;
import java.util.UUID;

/**
 * The .gooey files that the person opened. The app keeps a copy of each,
 * because another app lends a file only once. A file has a folder of its own,
 * whose name is the file's id.
 */
final class Files {
    /** The largest file taken. A page is text that somebody wrote. */
    static final int MAX_BYTES = 1 << 20;

    private static final String PART = ".part";

    static final class TooLarge extends IOException {}

    static final class Entry {
        final String id;
        final String name;
        private final long opened;

        Entry(String id, String name, long opened) {
            this.id = id;
            this.name = name;
            this.opened = opened;
        }
    }

    private final File root;

    Files(File root) {
        this.root = root;
    }

    /** Every file, the newest first. */
    synchronized List<Entry> list() {
        List<Entry> out = new ArrayList<>();
        File[] folders = root.listFiles(File::isDirectory);
        for (File folder : folders == null ? new File[0] : folders) {
            File[] in = folder.listFiles();
            if (in != null && in.length == 1) {
                out.add(new Entry(folder.getName(), in[0].getName(), folder.lastModified()));
            }
        }
        out.sort(Comparator.comparingLong((Entry e) -> e.opened).reversed().thenComparing(e -> e.name));
        return out;
    }

    /** Keeps a copy of what in holds. The same file opened again is the one that is there. */
    synchronized Entry add(String name, InputStream in) throws IOException {
        byte[] bytes = read(in);
        String clean = clean(name);
        for (Entry e : list()) {
            if (e.name.equals(clean) && file(e.id).length() == bytes.length
                    && Arrays.equals(java.nio.file.Files.readAllBytes(file(e.id).toPath()), bytes)) {
                file(e.id).getParentFile().setLastModified(System.currentTimeMillis());
                return e;
            }
        }
        File[] left = root.listFiles((dir, file) -> file.endsWith(PART));
        for (File part : left == null ? new File[0] : left) part.delete(); // of an app that ended here

        String id = UUID.randomUUID().toString();
        // Written elsewhere first, so that no list shows half a file.
        File part = new File(root, id + PART);
        if (!root.isDirectory() && !root.mkdirs()) throw new IOException("no folder for the files");
        java.nio.file.Files.write(part.toPath(), bytes);
        File folder = new File(root, id);
        if (!folder.mkdir() || !part.renameTo(new File(folder, clean))) {
            part.delete();
            folder.delete();
            throw new IOException("the file cannot be kept");
        }
        return new Entry(id, clean, folder.lastModified());
    }

    synchronized void remove(String id) {
        try {
            File file = file(id);
            file.delete();
            file.getParentFile().delete();
        } catch (FileNotFoundException e) {
            // It is gone already.
        }
    }

    InputStream open(String id) throws FileNotFoundException {
        return new FileInputStream(file(id));
    }

    /** The one file in the folder id. An id that this class did not make names nothing. */
    private File file(String id) throws FileNotFoundException {
        if (id.matches("[0-9a-f-]{36}")) {
            File[] in = new File(root, id).listFiles();
            if (in != null && in.length == 1) return in[0];
        }
        throw new FileNotFoundException(id);
    }

    private static byte[] read(InputStream in) throws IOException {
        ByteArrayOutputStream out = new ByteArrayOutputStream();
        byte[] buffer = new byte[1 << 14];
        for (int n; (n = in.read(buffer)) >= 0; ) {
            out.write(buffer, 0, n);
            if (out.size() > MAX_BYTES) throw new TooLarge();
        }
        return out.toByteArray();
    }

    /** A name that another app gave, as the name of a file here. */
    static String clean(String name) {
        String s = name == null ? "" : name.replaceAll("[/\\\\\\p{Cntrl}]", " ").trim();
        s = s.replaceAll("^\\.+", "");
        if (s.length() > 80) s = s.substring(s.length() - 80);
        return s.isEmpty() ? "page.gooey" : s;
    }
}
