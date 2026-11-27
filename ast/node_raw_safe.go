// Copyright 2026 ByteDance Inc.
// SPDX-License-Identifier: Apache-2.0

package ast

// IsRawSafe reports whether the node contains raw JSON, using the same atomic
// read as TypeSafe. It can be called while another reader parses the node.
func (self *Node) IsRawSafe() bool {
	return self != nil && self.isRaw()
}
