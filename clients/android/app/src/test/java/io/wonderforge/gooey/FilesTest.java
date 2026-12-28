package io.wonderforge.gooey;

import static org.junit.Assert.assertArrayEquals;
import static org.junit.Assert.assertEquals;
import static org.junit.Assert.assertThrows;
import static org.junit.Assert.assertTrue;

import java.io.ByteArrayInputStream;
import java.io.File;
import java.io.FileNotFoundException;
import java.io.IOException;
import java.io.InputStream;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import org.junit.Before;
import org.junit.Rule;
import org.junit.Test;
import org.junit.rules.TemporaryFolder;

public final class FilesTest {
    @Rule public final TemporaryFolder folder = new TemporaryFolder();
    private File root;
    private io.wonderforge.gooey.Files files;

    @Before
    public void make() {
        root = new File(folder.getRoot(), "gooey"); // it is not there until the first file
        files = new io.wonderforge.gooey.Files(root);
    }

    private static InputStream text(String s) {
        return new ByteArrayInputStream(s.getBytes(StandardCharsets.UTF_8));
    }

    @Test
    public void aFileIsKeptReadAndRemoved() throws IOException {
        assertTrue(files.list().isEmpty());
        String id = files.add("hello.gooey", text("<Gooey/>")).id;
        assertEquals("hello.gooey", files.list().get(0).name);
        try (InputStream in = files.open(id)) {
            assertArrayEquals("<Gooey/>".getBytes(StandardCharsets.UTF_8), in.readAllBytes());
        }
        files.remove(id);
        files.remove(id);
        assertTrue(files.list().isEmpty());
        assertThrows(FileNotFoundException.class, () -> files.open(id));
        assertEquals(0, root.list().length);
    }

    @Test
    public void theSameFileTwiceIsOneAndANewVersionIsAnother() throws IOException {
        String first = files.add("a.gooey", text("1")).id;
        assertEquals(first, files.add("a.gooey", text("1")).id);
        files.add("a.gooey", text("2"));
        files.add("b.gooey", text("1"));
        assertEquals(3, files.list().size());
    }

    @Test
    public void aFileThatIsTooLargeLeavesNothing() {
        byte[] large = new byte[io.wonderforge.gooey.Files.MAX_BYTES + 1];
        assertThrows(io.wonderforge.gooey.Files.TooLarge.class,
                () -> files.add("a.gooey", new ByteArrayInputStream(large)));
        assertTrue(files.list().isEmpty());
    }

    @Test
    public void halfAFileOfAnAppThatEndedGoes() throws IOException {
        assertTrue(root.mkdir());
        Files.write(new File(root, "1.part").toPath(), new byte[] {1});
        assertTrue(files.list().isEmpty());
        files.add("a.gooey", text("1"));
        assertEquals(1, root.list().length);
    }

    @Test
    public void anIdNamesNoFileOutsideTheFolder() throws IOException {
        File secret = new File(folder.getRoot(), "secret");
        assertTrue(secret.mkdir());
        Files.write(new File(secret, "key").toPath(), new byte[] {1});
        for (String id : new String[] {"../secret", "", ".", "..", "secret", "../../etc"}) {
            assertThrows(id, FileNotFoundException.class, () -> files.open(id));
        }
    }

    @Test
    public void aNameFromAnotherAppIsMadeSafe() {
        assertEquals("page.gooey", io.wonderforge.gooey.Files.clean(null));
        assertEquals("page.gooey", io.wonderforge.gooey.Files.clean(".."));
        assertEquals("etc passwd", io.wonderforge.gooey.Files.clean("../etc/passwd").replaceAll(" +", " ").trim());
        assertEquals("a b.gooey", io.wonderforge.gooey.Files.clean("a\nb.gooey"));
        assertEquals(80, io.wonderforge.gooey.Files.clean("x".repeat(200) + ".gooey").length());
    }
}
