#if os(iOS)
import AVFoundation
import QuartzCore
import SwiftUI
import UIKit

/// The avatar's video in the assistant's place on the call screen (#29298, docs/apple/calls.md "The avatar's video"): a
/// display layer the call's avatar (`VoiceAvatar`) fills, one picture per step of a display link that runs only while
/// the video is wanted (the avatar's place seen, the switch on, motion allowed). Each step asks the avatar which picture
/// is due by the voice the owner hears; a picture already shown is not drawn again. Drawn only; the call screen decides
/// when it is in front of the assistant's own picture (`VoiceAvatar.showing`).
struct CallAvatarVideo: UIViewRepresentable {
    let avatar: VoiceAvatar
    /// The display link runs.
    let runs: Bool
    /// The pictures fill the round face (its corners cut by the circle anyway); off, the whole picture fits the box
    /// (the large video: never cut).
    var fills = true

    func makeUIView(context: Context) -> CallAvatarVideoView {
        let view = CallAvatarVideoView()
        view.avatar = avatar
        return view
    }

    func updateUIView(_ view: CallAvatarVideoView, context: Context) {
        view.avatar = avatar
        view.running = runs
        view.fills = fills
    }

    static func dismantleUIView(_ view: CallAvatarVideoView, coordinator: ()) {
        view.running = false
    }
}

/// The display layer and its display link (`CallAvatarVideo`).
final class CallAvatarVideoView: UIView {
    override class var layerClass: AnyClass { AVSampleBufferDisplayLayer.self }

    weak var avatar: VoiceAvatar?
    var fills = true {
        didSet { if fills != oldValue { display.videoGravity = fills ? .resizeAspectFill : .resizeAspect } }
    }
    var running = false {
        didSet { if running != oldValue { sync() } }
    }
    private var link: CADisplayLink?

    private var display: AVSampleBufferDisplayLayer { layer as! AVSampleBufferDisplayLayer } // swiftlint:disable:this force_cast

    override init(frame: CGRect) {
        super.init(frame: frame)
        display.videoGravity = .resizeAspectFill
        isUserInteractionEnabled = false
        isAccessibilityElement = false
    }

    @available(*, unavailable)
    required init?(coder: NSCoder) { fatalError("init(coder:) is not used") }

    override func didMoveToWindow() {
        super.didMoveToWindow()
        sync()
    }

    /// The link runs while the view is in a window and running; the avatar is 25 pictures a second, so 30 steps do.
    private func sync() {
        let wanted = running && window != nil
        if wanted, link == nil {
            let link = CADisplayLink(target: CallAvatarVideoTick(self), selector: #selector(CallAvatarVideoTick.step))
            link.preferredFrameRateRange = CAFrameRateRange(minimum: 24, maximum: 30, preferred: 30)
            link.add(to: .main, forMode: .common)
            self.link = link
        } else if !wanted, let link {
            link.invalidate()
            self.link = nil
        }
    }

    fileprivate func step() {
        guard let picture = avatar?.picture(), let sample = VoiceAvatarDecoder.displaySample(picture) else { return }
        let renderer = display.sampleBufferRenderer
        if renderer.status == .failed { renderer.flush() }
        renderer.enqueue(sample)
    }
}

/// The display link's target: it holds the view weakly (a link keeps its target).
private final class CallAvatarVideoTick: NSObject {
    private weak var view: CallAvatarVideoView?

    init(_ view: CallAvatarVideoView) {
        self.view = view
    }

    @objc func step() {
        view?.step()
    }
}

/// The call screen's Show Avatar (#29298): a round button beside Minimize, filled while it is on, shown only on a call
/// whose extension has an avatar. Its state is kept on the device for every call (`VoiceAvatarPreference`).
struct CallAvatarSwitch: View {
    let avatar: VoiceAvatar

    var body: some View {
        if avatar.negotiated {
            let on = avatar.enabled
            Button {
                Haptics.tap()
                avatar.setEnabled(!on)
            } label: {
                ThemedIcon(Theme.Icon.callAvatarVideo)
                    .font(Theme.Font.heading)
                    .foregroundStyle(on ? Theme.Shell.inkText : Theme.Shell.ink)
                    .scaledFrame(width: Theme.Size.wellL, height: Theme.Size.wellL)
                    .background(on ? Theme.Shell.ink : Theme.Shell.roundMuted, in: .circle)
                    .tapTargetFrame()
                    .contentShape(.circle)
            }
            .buttonStyle(.plain)
            // A switch to VoiceOver ("Show Avatar, switch button, on"), whatever it looks like.
            .accessibilityRepresentation {
                Toggle(isOn: Binding(get: { avatar.enabled }, set: { avatar.setEnabled($0) })) {
                    Text("Show Avatar [Call Control]")
                }
            }
            .accessibilityHint("Shows the assistant's talking avatar during calls")
            .accessibilityIdentifier("call-avatar-switch")
            .accessibilityShowsLargeContentViewer {
                ThemedIcon(Theme.Icon.callAvatarVideo)
                Text("Show Avatar [Call Control]")
            }
        }
    }
}
#endif
