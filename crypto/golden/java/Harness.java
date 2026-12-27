import constants.net.ServerConstants;
import net.encryption.InitializationVector;
import net.encryption.MapleAESOFB;
import net.encryption.MapleCustomEncryption;

import java.io.IOException;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.nio.file.Path;
import java.util.Arrays;
import java.util.HexFormat;
import java.util.Random;

/**
 * Generates golden test vectors from the compiled Voyage-Server Java crypto classes
 * (MapleAESOFB and MapleCustomEncryption) for Go parity verification.
 *
 * Usage (with Java 21):
 *   java -cp /path/to/voyage-server.jar crypto/golden/java/Harness.java crypto/golden/testdata
 */
public class Harness {
    private static final HexFormat HEX = HexFormat.of();

    private static final byte[][] FIXED_IVS = new byte[][]{
            {(byte) 0x01, (byte) 0x02, (byte) 0x03, (byte) 0x04},
            {(byte) 0x52, (byte) 0x30, (byte) 0x78, (byte) 0xAB},
            {(byte) 0x46, (byte) 0x72, (byte) 0x7A, (byte) 0xD5},
            {(byte) 0xDE, (byte) 0xAD, (byte) 0xBE, (byte) 0xEF},
            {(byte) 0x00, (byte) 0xFF, (byte) 0x80, (byte) 0x7F},
    };

    private static final int[] VERSIONS = new int[]{
            ServerConstants.VERSION & 0xFFFF,
            (0xFFFF - ServerConstants.VERSION) & 0xFFFF,
    };

    private static final int[] LENGTHS = new int[]{
            0, 1, 4, 5, 15, 16, 17,
            255, 256, 257,
            1455, 1456, 1457,
            2909, 2910, 2911,
            2915, 2916, 2917,
            4096,
    };

    public static void main(String[] args) throws IOException {
        if (args.length != 1) {
            System.err.println("Usage: java -cp voyage-server.jar Harness.java <output-dir>");
            System.exit(1);
        }
        Path outDir = Path.of(args[0]);
        Files.createDirectories(outDir);

        writeShandaVectors(outDir.resolve("shanda.json"));
        writeIVChainVectors(outDir.resolve("iv_chain.json"));
        writeAESCryptVectors(outDir.resolve("aes_crypt.json"));
        writePipelineVectors(outDir.resolve("pipeline.json"));

        System.out.println("Wrote golden vectors to " + outDir);
    }

    private static byte[] deterministicBytes(int length, long salt) {
        byte[] out = new byte[length];
        Random rng = new Random(0x564F59414745L ^ ((long) length * 0x9E3779B97F4A7C15L) ^ salt);
        rng.nextBytes(out);
        return out;
    }

    private static InitializationVector ivOf(byte[] bytes) {
        InitializationVector iv = InitializationVector.generateSend();
        System.arraycopy(bytes, 0, iv.getBytes(), 0, 4);
        return iv;
    }

    private static byte[] currentIV(MapleAESOFB aes) {
        // MapleAESOFB.toString() returns "IV: XX XX XX XX" using HexTool.toHexString(this.iv).
        String s = aes.toString();
        if (!s.startsWith("IV: ")) {
            throw new IllegalStateException("Unexpected MapleAESOFB.toString(): " + s);
        }
        String compact = s.substring(4).replace(" ", "");
        return HEX.parseHex(compact);
    }

    private static int headerToInt(byte[] header) {
        return ((header[0] & 0xFF) << 24)
                | ((header[1] & 0xFF) << 16)
                | ((header[2] & 0xFF) << 8)
                | (header[3] & 0xFF);
    }

    private static void writeShandaVectors(Path path) throws IOException {
        StringBuilder sb = new StringBuilder();
        sb.append("{\n  \"ops\": [\n");
        for (int i = 0; i < LENGTHS.length; i++) {
            int len = LENGTHS[i];
            byte[] input = deterministicBytes(len, 1L);
            byte[] encrypted = MapleCustomEncryption.encryptData(input.clone());
            byte[] decrypted = MapleCustomEncryption.decryptData(encrypted.clone());
            if (!Arrays.equals(input, decrypted)) {
                throw new AssertionError("Java Shanda self-check failed for len=" + len);
            }
            byte[] decryptedRaw = MapleCustomEncryption.decryptData(input.clone());

            sb.append("    {\n");
            sb.append("      \"op\": \"shanda\",\n");
            sb.append("      \"length\": ").append(len).append(",\n");
            sb.append("      \"input_hex\": \"").append(HEX.formatHex(input)).append("\",\n");
            sb.append("      \"output_hex\": \"").append(HEX.formatHex(encrypted)).append("\",\n");
            sb.append("      \"decrypt_raw_hex\": \"").append(HEX.formatHex(decryptedRaw)).append("\"\n");
            sb.append("    }").append(i + 1 < LENGTHS.length ? "," : "").append("\n");
        }
        sb.append("  ]\n}\n");
        Files.writeString(path, sb.toString(), StandardCharsets.UTF_8);
    }

    private static void writeIVChainVectors(Path path) throws IOException {
        StringBuilder sb = new StringBuilder();
        sb.append("{\n  \"chains\": [\n");
        for (int i = 0; i < FIXED_IVS.length; i++) {
            byte[] cur = FIXED_IVS[i].clone();
            sb.append("    {\n");
            sb.append("      \"iv_in\": \"").append(HEX.formatHex(cur)).append("\",\n");
            sb.append("      \"steps\": [\n");
            for (int step = 0; step < 32; step++) {
                cur = MapleAESOFB.getNewIv(cur);
                sb.append("        \"").append(HEX.formatHex(cur)).append("\"")
                        .append(step + 1 < 32 ? "," : "").append("\n");
            }
            sb.append("      ],\n");
            sb.append("      \"iv_out\": \"").append(HEX.formatHex(cur)).append("\"\n");
            sb.append("    }").append(i + 1 < FIXED_IVS.length ? "," : "").append("\n");
        }
        sb.append("  ]\n}\n");
        Files.writeString(path, sb.toString(), StandardCharsets.UTF_8);
    }

    private static void writeAESCryptVectors(Path path) throws IOException {
        StringBuilder sb = new StringBuilder();
        sb.append("{\n  \"vectors\": [\n");
        int total = FIXED_IVS.length * VERSIONS.length * LENGTHS.length;
        int idx = 0;
        for (byte[] iv : FIXED_IVS) {
            for (int version : VERSIONS) {
                for (int len : LENGTHS) {
                    MapleAESOFB aes = new MapleAESOFB(ivOf(iv), (short) version);
                    byte[] ivIn = currentIV(aes);
                    byte[] input = deterministicBytes(len, 2L + version);
                    byte[] header = aes.getPacketHeader(len);
                    int headerInt = headerToInt(header);
                    if (!aes.isValidHeader(headerInt)) {
                        throw new AssertionError("Java header validation failed");
                    }
                    int decodedLen = MapleAESOFB.getPacketLength(headerInt);
                    if (decodedLen != len) {
                        throw new AssertionError("Java header length mismatch: " + decodedLen + " != " + len);
                    }
                    byte[] output = aes.crypt(input.clone());
                    byte[] ivOut = currentIV(aes);
                    byte[] expectedNext = MapleAESOFB.getNewIv(ivIn);
                    if (!Arrays.equals(ivOut, expectedNext)) {
                        throw new AssertionError("Java IV advancement mismatch");
                    }

                    idx++;
                    sb.append("    {\n");
                    sb.append("      \"version\": ").append(version).append(",\n");
                    sb.append("      \"length\": ").append(len).append(",\n");
                    sb.append("      \"iv_in\": \"").append(HEX.formatHex(ivIn)).append("\",\n");
                    sb.append("      \"iv_out\": \"").append(HEX.formatHex(ivOut)).append("\",\n");
                    sb.append("      \"header_hex\": \"").append(HEX.formatHex(header)).append("\",\n");
                    sb.append("      \"input_hex\": \"").append(HEX.formatHex(input)).append("\",\n");
                    sb.append("      \"output_hex\": \"").append(HEX.formatHex(output)).append("\"\n");
                    sb.append("    }").append(idx < total ? "," : "").append("\n");
                }
            }
        }
        sb.append("  ]\n}\n");
        Files.writeString(path, sb.toString(), StandardCharsets.UTF_8);
    }

    private static void writePipelineVectors(Path path) throws IOException {
        StringBuilder sb = new StringBuilder();
        sb.append("{\n  \"sessions\": [\n");
        int totalSessions = FIXED_IVS.length * VERSIONS.length;
        int sIdx = 0;
        for (byte[] iv : FIXED_IVS) {
            for (int version : VERSIONS) {
                MapleAESOFB sender = new MapleAESOFB(ivOf(iv), (short) version);
                MapleAESOFB receiver = new MapleAESOFB(ivOf(iv), (short) version);
                byte[] sessionIvIn = currentIV(sender);

                sIdx++;
                sb.append("    {\n");
                sb.append("      \"version\": ").append(version).append(",\n");
                sb.append("      \"iv_in\": \"").append(HEX.formatHex(sessionIvIn)).append("\",\n");
                sb.append("      \"ops\": [\n");

                for (int i = 0; i < LENGTHS.length; i++) {
                    int len = LENGTHS[i];
                    byte[] input = deterministicBytes(len, 3L + sIdx * 31L + i);
                    byte[] opIvIn = currentIV(sender);

                    // Exact net/encryption/PacketEncoder.java:encode order:
                    // 1. header from current IV
                    // 2. Shanda encrypt payload
                    // 3. AES crypt payload (advances IV)
                    byte[] header = sender.getPacketHeader(input.length);
                    byte[] shanda = MapleCustomEncryption.encryptData(input.clone());
                    byte[] wirePayload = sender.crypt(shanda.clone());
                    byte[] opIvOut = currentIV(sender);

                    // Self-verify against exact net/encryption/PacketDecoder.java:decode order:
                    int headerInt = headerToInt(header);
                    if (!receiver.isValidHeader(headerInt)) {
                        throw new AssertionError("Receiver rejected header");
                    }
                    if (MapleAESOFB.getPacketLength(headerInt) != len) {
                        throw new AssertionError("Receiver length mismatch");
                    }
                    byte[] dec = receiver.crypt(wirePayload.clone());
                    MapleCustomEncryption.decryptData(dec);
                    if (!Arrays.equals(input, dec)) {
                        throw new AssertionError("Receiver round-trip mismatch");
                    }
                    if (!Arrays.equals(opIvOut, currentIV(receiver))) {
                        throw new AssertionError("Receiver IV mismatch");
                    }

                    byte[] wireFrame = new byte[4 + wirePayload.length];
                    System.arraycopy(header, 0, wireFrame, 0, 4);
                    System.arraycopy(wirePayload, 0, wireFrame, 4, wirePayload.length);

                    sb.append("        {\n");
                    sb.append("          \"op\": \"encode_packet\",\n");
                    sb.append("          \"length\": ").append(len).append(",\n");
                    sb.append("          \"iv_in\": \"").append(HEX.formatHex(opIvIn)).append("\",\n");
                    sb.append("          \"iv_out\": \"").append(HEX.formatHex(opIvOut)).append("\",\n");
                    sb.append("          \"header_hex\": \"").append(HEX.formatHex(header)).append("\",\n");
                    sb.append("          \"input_hex\": \"").append(HEX.formatHex(input)).append("\",\n");
                    sb.append("          \"shanda_hex\": \"").append(HEX.formatHex(shanda)).append("\",\n");
                    sb.append("          \"output_hex\": \"").append(HEX.formatHex(wirePayload)).append("\",\n");
                    sb.append("          \"frame_hex\": \"").append(HEX.formatHex(wireFrame)).append("\"\n");
                    sb.append("        }").append(i + 1 < LENGTHS.length ? "," : "").append("\n");
                }

                byte[] sessionIvOut = currentIV(sender);
                sb.append("      ],\n");
                sb.append("      \"iv_out\": \"").append(HEX.formatHex(sessionIvOut)).append("\"\n");
                sb.append("    }").append(sIdx < totalSessions ? "," : "").append("\n");
            }
        }
        sb.append("  ]\n}\n");
        Files.writeString(path, sb.toString(), StandardCharsets.UTF_8);
    }
}
