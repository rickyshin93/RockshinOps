#import <Foundation/Foundation.h>
#import <Security/Security.h>
#import <CommonCrypto/CommonDigest.h>
#import <xpc/xpc.h>

#define ROC_APP_ID "dev.rockshinops.desktop"
#define ROC_CHARGE_ID ROC_APP_ID ".charge"

// Registrar exit codes 0–3 mirror SMAppServiceStatus, 4 is an error.
#define ROC_REGISTRAR_DEFERRED 5

#include "native/charge-helper/Result.h"

static NSString *rocSigningFingerprint(void) {
    SecCodeRef code = NULL;
    if (SecCodeCopySelf(kSecCSDefaultFlags, &code) != errSecSuccess) return nil;
    CFDictionaryRef info = NULL;
    OSStatus status = SecCodeCopySigningInformation((SecStaticCodeRef)code, kSecCSSigningInformation, &info);
    CFRelease(code);
    if (status != errSecSuccess) return nil;
    NSArray *chain = ((__bridge NSDictionary *)info)[(__bridge NSString *)kSecCodeInfoCertificates];
    SecCertificateRef leaf = (__bridge SecCertificateRef)chain.firstObject;
    CFDataRef data = leaf ? SecCertificateCopyData(leaf) : NULL;
    CFRelease(info);
    if (!data) return nil;
    // Code signing's certificate H"..." syntax takes the leaf's SHA-1 fingerprint.
    unsigned char digest[CC_SHA1_DIGEST_LENGTH];
    CC_SHA1(CFDataGetBytePtr(data), (CC_LONG)CFDataGetLength(data), digest);
    CFRelease(data);
    NSMutableString *hex = [NSMutableString string];
    for (unsigned i = 0; i < sizeof digest; i++) [hex appendFormat:@"%02x", digest[i]];
    return hex;
}

// Pin the peer to this process's signing leaf, including for a local, self-signed
// build without a team ID. The XPC runtime checks the actual sender on every message.
static inline NSString *rocPeerRequirement(NSString *identifier) {
    NSString *fingerprint = rocSigningFingerprint();
    return fingerprint ? [NSString stringWithFormat:@"identifier \"%@\" and certificate leaf = H\"%@\"", identifier, fingerprint] : nil;
}

// Service Management retains previous signing identities even after unregistering.
// Give each signing channel its own registration identity.
static inline NSString *rocRegistrarIdentifier(void) {
    NSString *fingerprint = rocSigningFingerprint();
    return fingerprint ? [@ROC_APP_ID ".charge.registration.v2." stringByAppendingString:fingerprint] : nil;
}

static inline NSString *rocScopedChargeService(void) {
    return [rocRegistrarIdentifier() stringByAppendingString:@".daemon"];
}
