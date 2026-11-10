#ifndef GORMLIN_COMPUTER_USE_PERMISSIONS_MAC_H
#define GORMLIN_COMPUTER_USE_PERMISSIONS_MAC_H

#define CU_PERM_SCREEN_RECORDING 1
#define CU_PERM_ACCESSIBILITY 2
#define CU_PERM_INPUT_MONITORING 4
#define CU_PERM_POST_EVENTS 8

// Asks macOS for each computer-use permission Gormlin lacks and returns the set granted now.
int cu_mac_request_permissions(void);

#endif
