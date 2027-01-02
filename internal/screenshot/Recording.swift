import AVFoundation
import CoreImage
import ImageIO
import UniformTypeIdentifiers

// ScreenCaptureKit finishes one self-contained movie per unpaused interval.
@_cdecl("RSJoinClips")
func joinClips(_ paths: NSArray, _ completion: @escaping @convention(block) (AVAsset?, Double, NSString?) -> Void) {
    let urls = paths as! [URL]
    Task { @MainActor in
        do {
            let movie = AVMutableComposition()
            for url in urls {
                let segment = AVURLAsset(url: url)
                let duration = try await segment.load(.duration)
                guard duration.isNumeric, duration.seconds > 0 else { throw CocoaError(.fileReadCorruptFile) }
                if urls.count == 1 {
                    guard try await !segment.loadTracks(withMediaType: .video).isEmpty else { throw CocoaError(.fileReadCorruptFile) }
                    completion(segment, duration.seconds, nil)
                    return
                }
                try await movie.insertTimeRange(CMTimeRange(start: .zero, duration: duration), of: segment, at: movie.duration)
            }
            guard try await !movie.loadTracks(withMediaType: .video).isEmpty else { throw CocoaError(.fileReadCorruptFile) }
            completion(movie, movie.duration.seconds, nil)
        } catch {
            completion(nil, 0, error.localizedDescription as NSString)
        }
    }
}

// ImageIO retains the input images of a multi-frame destination until finalize.
// Encode one frame at a time and move its palette into the GIF89a local color table.
private func gifFrame(_ image: CGImage, to file: FileHandle, first: Bool) throws -> Data {
    let output = NSMutableData()
    guard let dest = CGImageDestinationCreateWithData(output, UTType.gif.identifier as CFString, 1, nil)
    else { throw CocoaError(.fileWriteUnknown) }
    CGImageDestinationAddImage(dest, image, nil)
    guard CGImageDestinationFinalize(dest) else { throw CocoaError(.fileWriteUnknown) }
    let raw = output as Data
    guard raw.count > 13, raw.starts(with: "GIF".utf8), raw.last == 0x3b else { throw CocoaError(.fileWriteUnknown) }
    // The logical screen descriptor ends at byte 13. Each table entry contains three RGB bytes.
    let table = raw[10] & 0x80 == 0 ? 0 : 3 * (2 << Int(raw[10] & 7))
    var offset = 13 + table
    var frame = Data([0x21, 0xf9, 4, 4, 0, 0, 0, 0])
    // Preserve the encoder's transparent color index, if any. Skip non-image extensions.
    while offset + 2 < raw.count, raw[offset] == 0x21 {
        if raw[offset + 1] == 0xf9, raw[offset + 2] == 4, offset + 8 <= raw.count {
            frame[3] |= raw[offset + 3] & 1
            frame[6] = raw[offset + 6]
        }
        offset += 2
        while offset < raw.count, raw[offset] != 0 { offset += Int(raw[offset]) + 1 }
        offset += 1
    }
    guard offset + 12 < raw.count, raw[offset] == 0x2c else { throw CocoaError(.fileWriteUnknown) }
    if first {
        var header = Data("GIF89a".utf8)
        header.append(raw[6..<(13 + table)])
        header.append(contentsOf: [0x21, 0xff, 11])
        header.append(contentsOf: "NETSCAPE2.0".utf8)
        header.append(contentsOf: [3, 1, 0, 0, 0])
        try file.write(contentsOf: header)
    }
    frame.append(raw[offset..<(offset + 9)])
    let flags = raw[offset + 9]
    if !first && flags & 0x80 == 0 {
        guard table > 0 else { throw CocoaError(.fileWriteUnknown) }
        frame.append((flags & 0x40) | 0x80 | (raw[10] & 7))
        frame.append(raw[13..<(13 + table)])
    } else {
        frame.append(flags)
    }
    frame.append(raw[(offset + 10)..<(raw.count - 1)])
    return frame
}

private func animatedGIF(_ asset: AVAsset, range: CMTimeRange, url: URL, fps: Int, edge: Int, work: Progress) async throws {
    let tracks = try await asset.loadTracks(withMediaType: .video)
    guard let track = tracks.first else { throw CocoaError(.fileReadCorruptFile) }
    let reader = try AVAssetReader(asset: asset)
    let output = AVAssetReaderTrackOutput(track: track, outputSettings: [
        kCVPixelBufferPixelFormatTypeKey as String: kCVPixelFormatType_32BGRA
    ])
    output.alwaysCopiesSampleData = false
    reader.add(output)
    reader.timeRange = range
    guard reader.startReading() else { throw reader.error ?? CocoaError(.fileReadCorruptFile) }
    defer { reader.cancelReading() }
    // Frame i belongs to the interval iff i/fps is strictly before its end.
    // Use the same rational boundary for source samples and the final flush.
    func frameLimit(_ time: CMTime) -> Int {
        Int(CMTimeConvertScale(time, timescale: CMTimeScale(fps), method: .roundTowardPositiveInfinity).value)
    }
    let count = max(1, frameLimit(range.duration))
    try Data().write(to: url, options: .withoutOverwriting)
    let file = try FileHandle(forWritingTo: url)
    let context = CIContext(options: [.cacheIntermediates: false])
    let space = CGColorSpace(name: CGColorSpace.sRGB)!
    var index = 0
    var pending: CVPixelBuffer?
    // A source sample may cover many output times or none. Scale it only when an output frame is due.
    func emit(until limit: Int) throws {
        guard let pixels = pending, index < limit else { return }
        let frame = autoreleasepool {
            let image = CIImage(cvPixelBuffer: pixels)
            let size = image.extent.size
            let scale = min(1, CGFloat(edge) / max(size.width, size.height))
            let scaled = image.transformed(by: CGAffineTransform(scaleX: scale, y: scale))
            return context.createCGImage(scaled, from: scaled.extent.integral, format: .RGBA8, colorSpace: space)
        }
        guard let current = frame else { throw CocoaError(.fileReadCorruptFile) }
        var encoded = try autoreleasepool { try gifFrame(current, to: file, first: index == 0) }
        while index < limit {
            try Task.checkCancellation()
            let start = Double(index) / Double(fps)
            let end = min(Double(index + 1) / Double(fps), range.duration.seconds)
            let delay = max(1, Int(round(end * 100) - round(start * 100)))
            encoded[4] = UInt8(delay)
            try file.write(contentsOf: encoded)
            index += 1
            work.completedUnitCount = Int64(index * 100 / count)
        }
    }
    while let buffer = output.copyNextSampleBuffer() {
        try Task.checkCancellation()
        let time = buffer.presentationTimeStamp - range.start
        try emit(until: min(count, frameLimit(time)))
        if index == count { break }
        guard let pixels = buffer.imageBuffer else { throw CocoaError(.fileReadCorruptFile) }
        pending = pixels
    }
    if let error = reader.error { throw error }
    try emit(until: count)
    guard index == count else { throw CocoaError(.fileWriteUnknown) }
    try file.write(contentsOf: Data([0x3b]))
    try file.close()
}

@_cdecl("RSExportClip")
func exportClip(_ movie: AVAsset, _ url: NSURL, _ lower: Double, _ upper: Double, _ fps: Int, _ edge: Int,
                _ work: Progress, _ completion: @escaping @convention(block) (NSString?) -> Void) {
    let destination = url as URL
    let job = Task {
        do {
            try Task.checkCancellation()
            guard lower >= 0, upper > lower else { throw CocoaError(.fileWriteUnknown) }
            let range = CMTimeRange(start: CMTime(seconds: lower, preferredTimescale: 600),
                                    end: CMTime(seconds: upper, preferredTimescale: 600))
            if fps > 0 {
                try await animatedGIF(movie, range: range, url: destination, fps: fps, edge: edge, work: work)
            } else {
                if lower == 0, let file = movie as? AVURLAsset, upper >= (try await file.load(.duration)).seconds {
                    try FileManager.default.copyItem(at: file.url, to: destination)
                } else {
                    guard let session = AVAssetExportSession(asset: movie, presetName: AVAssetExportPresetHighestQuality)
                    else { throw CocoaError(.fileWriteUnknown) }
                    session.timeRange = range
                    try await session.export(to: destination, as: .mp4)
                }
            }
            try Task.checkCancellation()
            await MainActor.run { completion(nil) }
        } catch {
            await MainActor.run { completion(error.localizedDescription as NSString) }
        }
        work.cancellationHandler = nil
    }
    work.cancellationHandler = { job.cancel() }
    if work.isCancelled { job.cancel() }
}
